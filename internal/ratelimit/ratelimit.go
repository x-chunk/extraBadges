// Package ratelimit implements the token buckets of the v1 contract.
package ratelimit

import (
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

// Limit is the size of a token bucket. A zero Burst disables limiting.
type Limit struct {
	Rate  rate.Limit
	Burst int
}

// Limits holds the rate limit groups of the core. Modules bring their own
// through module.Route.
type Limits struct {
	// Public guards what clients call while browsing, keyed by IP.
	Public Limit
	// Auth guards login, account deletion and failed admin logins, keyed by IP.
	Auth Limit
	// User guards endpoints behind a token, keyed by user ID, except module
	// routes with a limit of their own.
	User Limit
}

// Default returns the limits documented in docs/api-v1.md.
func Default() Limits {
	return Limits{
		Public: Limit{Rate: 5, Burst: 30},
		Auth:   Limit{Rate: rate.Every(10 * time.Second), Burst: 5},
		User:   Limit{Rate: 2, Burst: 20},
	}
}

// idle is how long a bucket is kept after its last request.
const idle = 10 * time.Minute

// Limiter keeps a bucket per key.
type Limiter struct {
	limit Limit
	now   func() time.Time

	mu        sync.Mutex
	buckets   map[string]*bucket
	lastSweep time.Time
}

type bucket struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

func New(limit Limit, now func() time.Time) *Limiter {
	return &Limiter{limit: limit, now: now, buckets: make(map[string]*bucket)}
}

// Take spends a token from key's bucket. When the bucket is empty it sets
// Retry-After on w and returns a rate_limited error.
func (l *Limiter) Take(w http.ResponseWriter, key string) error {
	if l.limit.Burst <= 0 {
		return nil
	}
	wait := l.reserve(key)
	if wait <= 0 {
		return nil
	}
	w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
	return httpx.RateLimited()
}

// reserve returns how long key has to wait for a token, spending one if there
// is no wait.
func (l *Limiter) reserve(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	// Sweep idle buckets so arbitrary source IPs cannot grow the map forever.
	if now.Sub(l.lastSweep) > idle {
		for k, b := range l.buckets {
			if now.Sub(b.lastSeen) > idle {
				delete(l.buckets, k)
			}
		}
		l.lastSweep = now
	}
	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{lim: rate.NewLimiter(l.limit.Rate, l.limit.Burst)}
		l.buckets[key] = b
	}
	b.lastSeen = now
	res := b.lim.ReserveN(now, 1)
	wait := res.DelayFrom(now)
	if wait > 0 {
		res.CancelAt(now)
	}
	return wait
}

// ClientIP returns the address a request came from, as a rate limit key. When the connection comes
// from a trusted proxy, the proxy-supplied X-Real-IP header wins.
func ClientIP(r *http.Request, trusted []netip.Prefix) string {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	addr = addr.Unmap()
	for _, p := range trusted {
		if !p.Contains(addr) {
			continue
		}
		if real, err := netip.ParseAddr(strings.TrimSpace(r.Header.Get("X-Real-IP"))); err == nil {
			return network(real.Unmap())
		}
		break
	}
	return network(addr)
}

// network returns an IPv4 address as is and the /64 of an IPv6 one: a single
// subscriber gets at least that much, so its addresses are free to rotate.
func network(addr netip.Addr) string {
	if addr.Is4() {
		return addr.String()
	}
	return netip.PrefixFrom(addr.WithZone(""), 64).Masked().String()
}

package ratelimit

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

func TestTake(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := New(Limit{Rate: rate.Every(10 * time.Second), Burst: 2}, func() time.Time { return now })
	take := func(key string) (retryAfter string, err error) {
		rec := httptest.NewRecorder()
		err = l.Take(rec, key)
		return rec.Header().Get("Retry-After"), err
	}
	for range 2 {
		if _, err := take("a"); err != nil {
			t.Fatal(err)
		}
	}
	// A rejected request must not push the next free token further away.
	for range 3 {
		retry, err := take("a")
		var e *httpx.Error
		if !errors.As(err, &e) || e.Status != http.StatusTooManyRequests || retry != "10" {
			t.Fatalf("got %v, Retry-After %q", err, retry)
		}
	}
	if _, err := take("b"); err != nil {
		t.Fatalf("another key is limited: %v", err)
	}
	now = now.Add(3500 * time.Millisecond)
	if retry, _ := take("a"); retry != "7" {
		t.Fatalf("Retry-After = %q, want 6.5 s rounded up", retry)
	}
	now = now.Add(6500 * time.Millisecond)
	if _, err := take("a"); err != nil {
		t.Fatalf("after waiting: %v", err)
	}
}

func TestZeroBurstDisables(t *testing.T) {
	l := New(Limit{}, time.Now)
	for range 100 {
		if err := l.Take(httptest.NewRecorder(), "a"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSweep(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	l := New(Limit{Rate: 1, Burst: 1}, func() time.Time { return now })
	_ = l.Take(httptest.NewRecorder(), "a")
	now = now.Add(idle + time.Second)
	_ = l.Take(httptest.NewRecorder(), "b")
	if len(l.buckets) != 1 {
		t.Fatalf("%d buckets, want the idle one swept", len(l.buckets))
	}
}

func TestClientIP(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("fd00::1/128"), netip.MustParsePrefix("172.16.0.0/12")}
	for _, tt := range []struct{ remote, realIP, want string }{
		{"10.0.0.1:1", "", "10.0.0.1"},
		{"[::ffff:10.0.0.1]:1", "", "10.0.0.1"},
		{"[2001:db8:1:2:3:4:5:6]:1", "", "2001:db8:1:2::/64"},
		{"[2001:db8:1:2::9]:1", "", "2001:db8:1:2::/64"},
		{"[2001:db8:1:3::9]:1", "", "2001:db8:1:3::/64"},
		{"[fe80::1%eth0]:1", "", "fe80::/64"},
		{"172.17.0.1:1", "2001:db8:1:2::9", "2001:db8:1:2::/64"},
		{"[fd00::1]:1", "1.1.1.1", "1.1.1.1"},
		{"[fd00::2]:1", "1.1.1.1", "fd00::/64"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = tt.remote
		r.Header.Set("X-Real-IP", tt.realIP)
		if got := ClientIP(r, trusted); got != tt.want {
			t.Errorf("ClientIP(%s, %q) = %s, want %s", tt.remote, tt.realIP, got, tt.want)
		}
	}
}

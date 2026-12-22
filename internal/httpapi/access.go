package httpapi

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

// perIP spends a token of the client's IP on every request.
func (s *server) perIP(l *ratelimit.Limiter, next httpx.HandlerFunc) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		if err := l.Take(w, ratelimit.ClientIP(r, s.TrustedProxies)); err != nil {
			return err
		}
		return next(w, r)
	}
}

// admin rejects requests without the admin token. Only the rejected ones
// count against the auth limit.
func (s *server) admin(next httpx.HandlerFunc) httpx.HandlerFunc {
	reject := s.perIP(s.auth, func(http.ResponseWriter, *http.Request) error { return httpx.Unauthorized() })
	return func(w http.ResponseWriter, r *http.Request) error {
		got := bearer(r)
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.AdminToken)) != 1 {
			return reject(w, r)
		}
		return next(w, r)
	}
}

// bearer returns the request's bearer token, or "" if there is none.
func bearer(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return token
}

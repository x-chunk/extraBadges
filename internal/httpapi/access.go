package httpapi

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"go.mauve.xchunk.org/orbit/internal/auth"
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
	reject := s.perIP(s.authLimit, func(http.ResponseWriter, *http.Request) error { return httpx.Unauthorized() })
	return func(w http.ResponseWriter, r *http.Request) error {
		got := bearer(r)
		if got == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.AdminToken)) != 1 {
			return reject(w, r)
		}
		return next(w, r)
	}
}

// authenticated requires a live Orbit token and records its user.
func (s *server) authenticated(next httpx.HandlerFunc) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := s.tokens.UserID(r.Context(), bearer(r))
		if errors.Is(err, auth.ErrInvalidToken) {
			return httpx.Unauthorized()
		}
		if err != nil {
			return err
		}
		httpx.SetUserID(r.Context(), id)
		return next(w, r)
	}
}

// user is authenticated plus a rate limit per user.
func (s *server) user(l *ratelimit.Limiter, next httpx.HandlerFunc) httpx.HandlerFunc {
	return s.authenticated(func(w http.ResponseWriter, r *http.Request) error {
		if err := l.Take(w, strconv.FormatInt(httpx.UserID(r.Context()), 10)); err != nil {
			return err
		}
		return next(w, r)
	})
}

// bearer returns the request's bearer token, or "" if there is none.
func bearer(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return token
}

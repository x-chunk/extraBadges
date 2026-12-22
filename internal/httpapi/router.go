// Package httpapi is the Orbit core: it serves the v1 API and mounts modules.
package httpapi

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"go.mauve.xchunk.org/orbit/internal/auth"
	"go.mauve.xchunk.org/orbit/internal/client"
	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

// ClientMark is the icon and text shared by every client mark.
type ClientMark struct {
	EmojiID int64  `json:"emoji_id,omitempty"`
	Text    string `json:"text"`
}

// Deps holds everything the core needs.
type Deps struct {
	DB         *sql.DB
	Modules    []module.Module
	Clients    client.Repository
	Log        *slog.Logger
	AdminToken string
	// VerifyInitData returns the user ID vouched for by Telegram initData.
	VerifyInitData func(raw string) (int64, error)
	// TokenTTL is how long a login lasts.
	TokenTTL time.Duration
	// ClientTTL is how long a client mark stays visible without renewal.
	ClientTTL time.Duration
	// Mark is served to clients by GET /v1/config.
	Mark   ClientMark
	Limits ratelimit.Limits
	// TrustedProxies are networks whose X-Real-IP header names the client.
	TrustedProxies []netip.Prefix
	// Now defaults to time.Now.
	Now func() time.Time
}

type server struct {
	Deps
	tokens *auth.Tokens

	public, authLimit *ratelimit.Limiter // keyed by IP
	perUser           *ratelimit.Limiter // keyed by user ID
}

// New migrates the database and builds the HTTP routes.
func New(ctx context.Context, d Deps) (http.Handler, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	for _, m := range d.Modules {
		if err := db.Migrate(ctx, d.DB, m.ID(), m.Migrations()); err != nil {
			return nil, err
		}
	}
	tokens, err := auth.NewTokens(ctx, d.DB, d.TokenTTL, d.Now)
	if err != nil {
		return nil, err
	}
	s := &server{
		Deps:      d,
		tokens:    tokens,
		public:    ratelimit.New(d.Limits.Public, d.Now),
		authLimit: ratelimit.New(d.Limits.Auth, d.Now),
		perUser:   ratelimit.New(d.Limits.User, d.Now),
	}
	return s.routes()
}

func (s *server) routes() (http.Handler, error) {
	mux := http.NewServeMux()
	handle := func(pattern string, h httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Handler(s.Log, h))
	}
	// Without the catch-all, net/http answers unknown paths and methods itself,
	// in plain text.
	handle("/", unknownEndpoint)
	handle("GET /healthz", health)
	handle("POST /v1/auth/login", s.perIP(s.authLimit, s.login))
	handle("DELETE /v1/auth/session", s.user(s.logout))
	handle("GET /v1/config", s.perIP(s.public, s.config))
	handle("POST /v1/lookup", s.perIP(s.public, s.lookup))
	handle("POST /v1/clients/register", s.perIP(s.authLimit, s.registerClient))
	handle("DELETE /v1/clients/me", s.perIP(s.authLimit, s.hideClient))
	handle("/v1/admin/", s.admin(unknownEndpoint))

	for _, m := range s.Modules {
		for _, r := range m.Routes() {
			switch r.Access {
			case module.Admin:
				handle(r.Pattern, s.admin(r.Handler))
			case module.User:
				handle(r.Pattern, s.user(r.Handler))
			default:
				return nil, fmt.Errorf("module %s: route %q has no access rule", m.ID(), r.Pattern)
			}
		}
	}
	return httpx.WithRequest(s.Log, mux), nil
}

func unknownEndpoint(http.ResponseWriter, *http.Request) error { return httpx.UnknownEndpoint() }

func health(w http.ResponseWriter, _ *http.Request) error {
	return httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) config(w http.ResponseWriter, _ *http.Request) error {
	return httpx.WriteJSON(w, http.StatusOK, map[string]ClientMark{"client_mark": s.Mark})
}

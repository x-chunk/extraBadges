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
	public, auth *ratelimit.Limiter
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
	s := &server{
		Deps:   d,
		public: ratelimit.New(d.Limits.Public, d.Now),
		auth:   ratelimit.New(d.Limits.Auth, d.Now),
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
	handle("GET /v1/config", s.perIP(s.public, s.config))
	handle("POST /v1/lookup", s.perIP(s.public, s.lookup))
	handle("POST /v1/clients/register", s.perIP(s.auth, s.registerClient))
	handle("DELETE /v1/clients/me", s.perIP(s.auth, s.hideClient))
	handle("/v1/admin/", s.admin(unknownEndpoint))

	for _, m := range s.Modules {
		for _, r := range m.Routes() {
			switch r.Access {
			case module.Admin:
				handle(r.Pattern, s.admin(r.Handler))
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

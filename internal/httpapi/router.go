// Package httpapi is the Orbit core: it serves the v1 API and mounts modules.
package httpapi

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"go.mauve.xchunk.org/orbit/internal/auth"
	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
	"go.mauve.xchunk.org/orbit/internal/settings"
)

// Deps holds everything the core needs.
type Deps struct {
	DB      *sql.DB
	Modules []module.Module
	// Disabled lists the IDs of modules that are off for clients. Their data
	// stays, and the admin can still manage it.
	Disabled   []string
	Log        *slog.Logger
	AdminToken string
	// VerifyInitData returns the user ID vouched for by Telegram initData.
	VerifyInitData func(raw string) (int64, error)
	// TokenTTL is how long a login lasts.
	TokenTTL time.Duration
	Limits   ratelimit.Limits
	// TrustedProxies are networks whose X-Real-IP header names the client.
	TrustedProxies []netip.Prefix
	// Now defaults to time.Now.
	Now func() time.Time
}

type server struct {
	Deps
	tokens   *auth.Tokens
	settings *settings.Store

	public, authLimit *ratelimit.Limiter // keyed by IP
	perUser           *ratelimit.Limiter // keyed by user ID
}

// New migrates the database and builds the HTTP routes.
func New(ctx context.Context, d Deps) (http.Handler, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	for _, id := range d.Disabled {
		if !slices.ContainsFunc(d.Modules, func(m module.Module) bool { return m.ID() == id }) {
			return nil, fmt.Errorf("cannot disable unknown module %q", id)
		}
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
	store, err := settings.New(ctx, d.DB)
	if err != nil {
		return nil, err
	}
	s := &server{
		Deps:      d,
		settings:  store,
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
	handle("DELETE /v1/auth/session", s.user(s.perUser, s.logout))
	handle("DELETE /v1/me", s.perIP(s.authLimit, s.authenticated(s.deleteMe)))
	handle("GET /v1/config", s.perIP(s.public, s.config))
	handle("POST /v1/lookup", s.perIP(s.public, s.lookup))
	handle("/v1/admin/", s.admin(unknownEndpoint))
	handle("GET /v1/admin/stats", s.admin(s.adminStats))
	handle("GET /v1/admin/users/{user_id}", s.admin(s.adminGetUser))
	handle("DELETE /v1/admin/users/{user_id}", s.admin(s.adminDeleteUser))
	handle("GET /v1/admin/features", s.admin(s.listFeatures))
	handle("PUT /v1/admin/features/{feature_id}", s.admin(s.putFeature))
	handle("DELETE /v1/admin/features/{feature_id}", s.admin(s.deleteFeature))
	handle("GET /v1/admin/client-versions", s.admin(s.getClientVersions))
	handle("PUT /v1/admin/client-versions", s.admin(s.putClientVersions))

	for _, m := range s.Modules {
		for _, r := range m.Routes() {
			switch r.Access {
			case module.Admin:
				handle(r.Pattern, s.admin(r.Handler))
			case module.User:
				if slices.Contains(s.Disabled, m.ID()) {
					r.Handler = moduleDisabled
				}
				limiter := s.perUser
				if r.Limit != (ratelimit.Limit{}) {
					limiter = ratelimit.New(r.Limit, s.Now)
				}
				handle(r.Pattern, s.user(limiter, r.Handler))
			default:
				return nil, fmt.Errorf("module %s: route %q has no access rule", m.ID(), r.Pattern)
			}
		}
	}
	return httpx.WithRequest(s.Log, mux), nil
}

func unknownEndpoint(http.ResponseWriter, *http.Request) error { return httpx.UnknownEndpoint() }

func moduleDisabled(http.ResponseWriter, *http.Request) error { return httpx.ModuleDisabled() }

// enabled returns the modules that clients may use.
func (s *server) enabled() []module.Module {
	return slices.DeleteFunc(slices.Clone(s.Modules), func(m module.Module) bool {
		return slices.Contains(s.Disabled, m.ID())
	})
}

func health(w http.ResponseWriter, _ *http.Request) error {
	return httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

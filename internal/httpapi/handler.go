// Package httpapi exposes badges over HTTP.
package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"go.mauve.xchunk.org/orbit/internal/badge"
	"go.mauve.xchunk.org/orbit/internal/client"
	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

// BadgeService is what the HTTP layer needs from the domain.
type BadgeService interface {
	Get(ctx context.Context, userID int64) (badge.Badge, error)
	List(ctx context.Context) ([]badge.Badge, error)
	GetMany(ctx context.Context, ids []int64) (map[int64]badge.Badge, error)
	Create(ctx context.Context, b badge.Badge) (badge.Badge, error)
	Put(ctx context.Context, b badge.Badge) (badge.Badge, error)
	Update(ctx context.Context, userID int64, p badge.Patch) (badge.Badge, error)
	Delete(ctx context.Context, userID int64) error
}

type Handler struct {
	svc            BadgeService
	clients        client.Repository
	verifyInitData func(raw string) (int64, error)
	clientTTL      time.Duration
	now            func() time.Time
	mark           ClientMark
	log            *slog.Logger
	trustedProxies []netip.Prefix
}

// ClientMark is the icon and text shared by every client mark.
type ClientMark struct {
	EmojiID int64  `json:"emoji_id,omitempty"`
	Text    string `json:"text"`
}

const adminPrefix = "/v1/admin"

// Deps holds everything the router needs.
type Deps struct {
	Badges     BadgeService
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

// NewRouter builds the HTTP routes.
func NewRouter(d Deps) http.Handler {
	if d.Now == nil {
		d.Now = time.Now
	}
	h := &Handler{
		svc:            d.Badges,
		clients:        d.Clients,
		verifyInitData: d.VerifyInitData,
		clientTTL:      d.ClientTTL,
		now:            d.Now,
		mark:           d.Mark,
		log:            d.Log,
		trustedProxies: d.TrustedProxies,
	}

	mux := http.NewServeMux()
	handle := func(pattern string, fn httpx.HandlerFunc) {
		mux.Handle(pattern, httpx.Handler(h.log, fn))
	}
	// Without the catch-all, net/http answers unknown paths and methods itself,
	// in plain text.
	handle("/", func(http.ResponseWriter, *http.Request) error { return httpx.UnknownEndpoint() })
	handle("GET /healthz", h.health)
	public := h.perIP(ratelimit.New(d.Limits.Public, d.Now))
	handle("GET /v1/config", public(h.config))
	handle("POST /v1/lookup", public(h.lookup))
	authLimiter := ratelimit.New(d.Limits.Auth, d.Now)
	auth := h.perIP(authLimiter)
	handle("POST /v1/clients/register", auth(h.registerClient))
	handle("DELETE /v1/clients/me", auth(h.hideClient))

	admin := h.requireAdmin(d.AdminToken, authLimiter)
	handle(adminPrefix+"/", admin(func(http.ResponseWriter, *http.Request) error { return httpx.UnknownEndpoint() }))
	handle("GET "+adminPrefix+"/badges", admin(h.list))
	handle("POST "+adminPrefix+"/badges", admin(h.create))
	handle("GET "+adminPrefix+"/badges/{user_id}", admin(h.get))
	handle("PUT "+adminPrefix+"/badges/{user_id}", admin(h.put))
	handle("PATCH "+adminPrefix+"/badges/{user_id}", admin(h.patch))
	handle("DELETE "+adminPrefix+"/badges/{user_id}", admin(h.delete))
	return httpx.WithRequest(h.log, mux)
}

// perIP spends a token of the client's IP on every request. Handlers wrapped
// with the same limiter share buckets.
func (h *Handler) perIP(l *ratelimit.Limiter) func(httpx.HandlerFunc) httpx.HandlerFunc {
	return func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			if err := l.Take(w, ratelimit.ClientIP(r, h.trustedProxies)); err != nil {
				return err
			}
			return next(w, r)
		}
	}
}

// requireAdmin rejects requests that lack the admin bearer token. Only the
// rejected ones count against the limit.
func (h *Handler) requireAdmin(token string, failures *ratelimit.Limiter) func(httpx.HandlerFunc) httpx.HandlerFunc {
	want := []byte(token)
	return func(next httpx.HandlerFunc) httpx.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) error {
			got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok || len(want) == 0 || subtle.ConstantTimeCompare([]byte(got), want) != 1 {
				if err := failures.Take(w, ratelimit.ClientIP(r, h.trustedProxies)); err != nil {
					return err
				}
				return httpx.Unauthorized()
			}
			return next(w, r)
		}
	}
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) error {
	return httpx.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) config(w http.ResponseWriter, _ *http.Request) error {
	return httpx.WriteJSON(w, http.StatusOK, map[string]ClientMark{"client_mark": h.mark})
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) error {
	badges, err := h.svc.List(r.Context())
	if err != nil {
		return badgeError(err)
	}
	return httpx.WriteJSON(w, http.StatusOK, badges)
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	b, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return badgeError(err)
	}
	return httpx.WriteJSON(w, http.StatusOK, b)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) error {
	var b badge.Badge
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &b); err != nil {
		return err
	}
	created, err := h.svc.Create(r.Context(), b)
	if err != nil {
		return badgeError(err)
	}
	w.Header().Set("Location", adminPrefix+"/badges/"+strconv.FormatInt(created.UserID, 10))
	return httpx.WriteJSON(w, http.StatusCreated, created)
}

func (h *Handler) put(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	var b badge.Badge
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &b); err != nil {
		return err
	}
	if b.UserID != 0 && b.UserID != id {
		return httpx.InvalidRequest("user_id: does not match the path")
	}
	b.UserID = id
	saved, err := h.svc.Put(r.Context(), b)
	if err != nil {
		return badgeError(err)
	}
	return httpx.WriteJSON(w, http.StatusOK, saved)
}

func (h *Handler) patch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	var p badge.Patch
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &p); err != nil {
		return err
	}
	updated, err := h.svc.Update(r.Context(), id, p)
	if err != nil {
		return badgeError(err)
	}
	return httpx.WriteJSON(w, http.StatusOK, updated)
}

func (h *Handler) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		return badgeError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// badgeError maps domain errors to API errors.
func badgeError(err error) error {
	switch {
	case errors.Is(err, badge.ErrNotFound):
		return httpx.NotFound(err.Error())
	case errors.Is(err, badge.ErrAlreadyExists):
		return httpx.Conflict(err.Error())
	case errors.Is(err, badge.ErrInvalid):
		return httpx.InvalidRequest("%s", err)
	default:
		return err
	}
}

package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

func TestDisabledModules(t *testing.T) {
	d := orbittest.OpenDB(t)
	modules := []string{"badges", "clients"}
	s := orbittest.NewWith(t, d, func(deps *httpapi.Deps) { deps.Disabled = modules },
		badges.New(d), clients.New(d, clients.Options{TTL: time.Hour}))

	if got, _ := configField(t, s, "modules"); got != `{}` {
		t.Fatalf("modules = %s", got)
	}
	s.Do("PUT", "/v1/clients/me", "", "").WantError(401, "unauthorized")
	s.Do("PUT", "/v1/clients/me", s.Login(1), "").WantError(503, "module_disabled")
	// The admin still manages the data, and lookup does not show it.
	s.Admin("PUT", "/v1/admin/badges/1", `{"emoji_id":2}`).Want(200, `{"user_id":1,"emoji_id":2,"description":""}`)
	s.Do("POST", "/v1/lookup", "", `{"ids":[1]}`).Want(200, `{"users":{}}`)
}

// limitedModule has a route with a rate limit of its own.
type limitedModule struct{ brokenModule }

func (limitedModule) Routes() []module.Route {
	ok := func(w http.ResponseWriter, _ *http.Request) error {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	return []module.Route{
		{Pattern: "GET /v1/shared", Access: module.User, Handler: ok},
		{Pattern: "PUT /v1/own", Access: module.User, Handler: ok,
			Limit: ratelimit.Limit{Rate: rate.Every(time.Minute), Burst: 2}},
	}
}

func TestRouteLimit(t *testing.T) {
	s := orbittest.NewWith(t, orbittest.OpenDB(t), func(deps *httpapi.Deps) {
		deps.Limits.User = ratelimit.Limit{Rate: rate.Every(time.Minute), Burst: 1}
	}, limitedModule{})
	one, two := s.Login(1), s.Login(2)
	s.Do("GET", "/v1/shared", one, "").Want(204, "")
	s.Do("GET", "/v1/shared", one, "").WantError(429, "rate_limited")
	// The two buckets do not touch each other, and each user has their own.
	s.Do("PUT", "/v1/own", one, "").Want(204, "")
	s.Do("PUT", "/v1/own", one, "").Want(204, "")
	rec := s.Do("PUT", "/v1/own", one, "")
	rec.WantError(429, "rate_limited")
	if got := rec.Header().Get("Retry-After"); got != "60" {
		t.Fatalf("Retry-After = %q", got)
	}
	s.Do("PUT", "/v1/own", two, "").Want(204, "")
	s.Do("GET", "/v1/shared", two, "").Want(204, "")
}

func TestDisableUnknownModule(t *testing.T) {
	d := orbittest.OpenDB(t)
	_, err := httpapi.New(context.Background(), httpapi.Deps{
		DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Disabled: []string{"bagdes"},
	})
	if err == nil {
		t.Fatal("a typo in the module ID went unnoticed")
	}
}

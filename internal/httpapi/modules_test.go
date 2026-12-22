package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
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

func TestDisableUnknownModule(t *testing.T) {
	d := orbittest.OpenDB(t)
	_, err := httpapi.New(context.Background(), httpapi.Deps{
		DB: d, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Disabled: []string{"bagdes"},
	})
	if err == nil {
		t.Fatal("a typo in the module ID went unnoticed")
	}
}

package httpapi_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

// newServer runs every module, as cmd/orbit does.
func newServer(t *testing.T) *orbittest.Server {
	t.Helper()
	return newServerOn(t, orbittest.OpenDB(t))
}

func newServerOn(t *testing.T, d *sql.DB) *orbittest.Server {
	t.Helper()
	var s *orbittest.Server
	s = orbittest.New(t, d, badges.New(d), clients.New(d, clients.Options{
		TTL:  time.Hour,
		Mark: clients.Mark{EmojiID: 5368324170671202286, Text: "Mauve user"},
		Now:  func() time.Time { return s.Now },
	}))
	return s
}

func TestHealth(t *testing.T) {
	newServer(t).Do("GET", "/healthz", "", "").Want(200, `{"status":"ok"}`)
}

func TestUnknownEndpoints(t *testing.T) {
	s := newServer(t)
	s.Do("GET", "/", "", "").WantError(404, "unknown_endpoint")
	s.Do("GET", "/v1/nope", "", "").WantError(404, "unknown_endpoint")
	s.Do("GET", "/v1/lookup", "", "").WantError(404, "unknown_endpoint")
	s.Do("GET", "/badges/1", "", "").WantError(404, "unknown_endpoint")
	s.Admin("GET", "/v1/admin/nope", "").WantError(404, "unknown_endpoint")
	s.Admin("POST", "/v1/admin/badges/1", "").WantError(404, "unknown_endpoint")
	// Without the token, nobody learns which admin paths exist.
	s.Do("GET", "/v1/admin/nope", "", "").WantError(401, "unauthorized")
}

func TestAdminAuth(t *testing.T) {
	s := newServer(t)
	s.Do("GET", "/v1/admin/badges", "", "").WantError(401, "unauthorized")
	s.Do("GET", "/v1/admin/badges", "nope", "").WantError(401, "unauthorized")
	r := httptest.NewRequest("GET", "/v1/admin/badges", nil)
	r.Header.Set("Authorization", orbittest.AdminToken)
	s.Send(r).WantError(401, "unauthorized")
	s.Admin("GET", "/v1/admin/badges", "").Want(200, `[]`)
}

func TestLookup(t *testing.T) {
	s := newServer(t)
	s.Admin("POST", "/v1/admin/badges", `{"user_id":1,"emoji_id":2}`)
	const badge = `{"users":{"1":{"badge":{"emoji_id":2,"description":""}}}}`

	s.Do("POST", "/v1/lookup", "", `{"ids":[1,42,1,-1,0]}`).Want(200, badge)
	s.Do("POST", "/v1/lookup", "", `{"ids":[]}`).Want(200, `{"users":{}}`)
	s.Do("POST", "/v1/lookup", "", `{}`).WantError(400, "invalid_request")
	s.Do("POST", "/v1/lookup", "", `{"ids":"x"}`).WantError(400, "invalid_request")

	ids := func(n int) string {
		list := make([]string, n)
		for i := range list {
			list[i] = fmt.Sprint(i + 1)
		}
		return `{"ids":[` + strings.Join(list, ",") + `]}`
	}
	s.Do("POST", "/v1/lookup", "", ids(100)).Want(200, badge)
	s.Do("POST", "/v1/lookup", "", ids(101)).
		Want(400, `{"error":{"code":"invalid_request","message":"ids: too many ids, max 100"}}`)
}

func TestRateLimits(t *testing.T) {
	d := orbittest.OpenDB(t)
	s := orbittest.NewWith(t, d, func(deps *httpapi.Deps) {
		limit := ratelimit.Limit{Rate: rate.Every(10 * time.Second), Burst: 1}
		deps.Limits = ratelimit.Limits{Public: limit, Auth: limit}
		deps.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("172.16.0.0/12")}
	}, badges.New(d))
	send := func(path, remote, realIP string) int {
		t.Helper()
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = remote + ":1234"
		r.Header.Set("X-Real-IP", realIP)
		return s.Send(r).Code
	}
	for i, tt := range []struct {
		path, remote, realIP string
		want                 int
	}{
		{"/v1/config", "10.0.0.1", "", 200},
		{"/v1/config", "10.0.0.1", "", 429},
		// Groups and addresses have their own buckets.
		{"/v1/admin/badges", "10.0.0.1", "", 401},
		{"/v1/admin/badges", "10.0.0.1", "", 429},
		{"/v1/config", "10.0.0.2", "", 200},
		{"/healthz", "10.0.0.1", "", 200},
		// Only a trusted proxy may name the client.
		{"/v1/config", "10.0.0.1", "9.9.9.9", 429},
		{"/v1/config", "172.17.0.1", "1.1.1.1", 200},
		{"/v1/config", "172.17.0.1", "2.2.2.2", 200},
		{"/v1/config", "172.17.0.1", "1.1.1.1", 429},
	} {
		if got := send(tt.path, tt.remote, tt.realIP); got != tt.want {
			t.Fatalf("request %d %+v: got %d", i, tt, got)
		}
	}
	// The right admin token works even when the address is out of guesses.
	r := httptest.NewRequest("GET", "/v1/admin/badges", nil)
	r.RemoteAddr = "10.0.0.1:1234"
	r.Header.Set("Authorization", "Bearer "+orbittest.AdminToken)
	s.Send(r).Want(200, `[]`)
}

// An extraBadges database tracks its schema in PRAGMA user_version.
func TestAdoptsLegacyDatabase(t *testing.T) {
	ctx := context.Background()
	const (
		badgesV1 = `CREATE TABLE badges (user_id INTEGER PRIMARY KEY, emoji_id INTEGER NOT NULL, title TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT '');
			INSERT INTO badges (user_id, emoji_id, title) VALUES (1, 2, 'old');`
		badgesV2 = `ALTER TABLE badges RENAME COLUMN title TO description;`
		clients  = `CREATE TABLE clients (user_id INTEGER PRIMARY KEY, last_seen TEXT NOT NULL, hidden INTEGER NOT NULL DEFAULT 0);
			INSERT INTO clients (user_id, last_seen) VALUES (1, '2026-12-22T09:59:00.123Z');`
	)
	const badge = `"badge":{"emoji_id":2,"description":"old"}`
	for _, tt := range []struct {
		version      int
		schema, want string
	}{
		{1, badgesV1, badge},
		{2, badgesV1 + badgesV2, badge},
		{3, badgesV1 + badgesV2 + clients, badge + `,"client":{}`},
	} {
		t.Run(fmt.Sprint("version ", tt.version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "legacy.db")
			raw, err := sql.Open("sqlite", "file:"+path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.ExecContext(ctx, tt.schema+fmt.Sprintf(`PRAGMA user_version = %d`, tt.version)); err != nil {
				t.Fatal(err)
			}
			raw.Close()

			// The second start must not take it for a legacy database again.
			for range 2 {
				d, err := db.Open(ctx, path)
				if err != nil {
					t.Fatal(err)
				}
				newServerOn(t, d).Do("POST", "/v1/lookup", "", `{"ids":[1]}`).
					Want(200, `{"users":{"1":{`+tt.want+`}}}`)
				d.Close()
			}
		})
	}
}

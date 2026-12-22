package httpapi_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

const everyone = `{"users":{"1":{"badge":{"emoji_id":2,"description":""},"client":{}},"3":{"badge":{"emoji_id":2,"description":""},"client":{}}}}`

// fill gives users 1 and 3 a badge and a client mark, and returns a token of
// user 1.
func fill(s *orbittest.Server) string {
	for _, id := range []string{"1", "3"} {
		s.Admin("PUT", "/v1/admin/badges/"+id, `{"emoji_id":2}`)
	}
	s.Do("PUT", "/v1/clients/me", s.Login(3), "").Want(204, "")
	token := s.Login(1)
	s.Do("PUT", "/v1/clients/me", token, "").Want(204, "")
	return token
}

func TestDeleteUser(t *testing.T) {
	for name, del := range map[string]func(s *orbittest.Server, token string) orbittest.Response{
		"by the user": func(s *orbittest.Server, token string) orbittest.Response { return s.Do("DELETE", "/v1/me", token, "") },
		"by the admin": func(s *orbittest.Server, _ string) orbittest.Response {
			return s.Admin("DELETE", "/v1/admin/users/1", "")
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			token := fill(s)
			tablet := s.Login(1)
			s.Do("POST", "/v1/lookup", "", `{"ids":[1,3]}`).Want(200, everyone)

			del(s, token).Want(204, "")
			s.Do("POST", "/v1/lookup", "", `{"ids":[1,3]}`).
				Want(200, `{"users":{"3":{"badge":{"emoji_id":2,"description":""},"client":{}}}}`)
			for _, dead := range []string{token, tablet} {
				s.Do("DELETE", "/v1/me", dead, "").WantError(401, "unauthorized")
			}
		})
	}
}

// brokenModule fails to delete, after the real modules have succeeded.
type brokenModule struct{ module.Module }

func (brokenModule) ID() string             { return "broken" }
func (brokenModule) Migrations() []string   { return nil }
func (brokenModule) Routes() []module.Route { return nil }
func (brokenModule) Lookup(context.Context, []int64) (map[int64]any, error) {
	return nil, nil
}
func (brokenModule) DeleteUser(context.Context, *sql.Tx, int64) error {
	return errors.New("disk on fire")
}

func TestDeleteUserIsAtomic(t *testing.T) {
	d := orbittest.OpenDB(t)
	var s *orbittest.Server
	s = orbittest.New(t, d, badges.New(d), clients.New(d, clients.Options{
		TTL: time.Hour,
		Now: func() time.Time { return s.Now },
	}), brokenModule{})
	token := fill(s)
	s.Do("DELETE", "/v1/me", token, "").Want(500, `{"error":{"code":"internal","message":"internal error"}}`)
	s.Do("POST", "/v1/lookup", "", `{"ids":[1,3]}`).Want(200, everyone)
	s.Do("PUT", "/v1/clients/me", token, "").Want(204, "")
}

func TestDeleteMeSharesTheLoginLimit(t *testing.T) {
	d := orbittest.OpenDB(t)
	s := orbittest.NewWith(t, d, func(deps *httpapi.Deps) {
		deps.Limits.Auth = ratelimit.Limit{Rate: rate.Every(time.Minute), Burst: 1}
	})
	s.Do("DELETE", "/v1/me", s.Login(1), "").WantError(429, "rate_limited")
}

func TestAdminUser(t *testing.T) {
	s := newServer(t)
	token := fill(s)
	s.Admin("GET", "/v1/admin/users/1", "").Want(200, `{"badge":{"emoji_id":2,"description":""},`+
		`"client":{"last_seen":"2026-12-22T10:00:00Z","hidden":false,"visible":true},"tokens":{"live":1},"user_id":1}`)
	s.Do("DELETE", "/v1/clients/me", token, "").Want(204, "")
	s.Now = s.Now.Add(30 * 24 * time.Hour)
	s.Admin("GET", "/v1/admin/users/1", "").Want(200, `{"badge":{"emoji_id":2,"description":""},`+
		`"client":{"last_seen":"2026-12-22T10:00:00Z","hidden":true,"visible":false},"tokens":{"live":0},"user_id":1}`)
	s.Admin("GET", "/v1/admin/users/42", "").Want(200, `{"badge":null,"client":null,"tokens":{"live":0},"user_id":42}`)
	s.Admin("GET", "/v1/admin/users/x", "").WantError(400, "invalid_request")
}

func TestAdminStats(t *testing.T) {
	s := newServer(t)
	s.Admin("GET", "/v1/admin/stats", "").Want(200, `{"badges":0,"users_with_live_tokens":0,"visible_client_marks":0}`)
	fill(s)
	s.Login(1)
	s.Admin("GET", "/v1/admin/stats", "").Want(200, `{"badges":2,"users_with_live_tokens":2,"visible_client_marks":2}`)
	s.Now = s.Now.Add(30 * 24 * time.Hour)
	s.Admin("GET", "/v1/admin/stats", "").Want(200, `{"badges":2,"users_with_live_tokens":0,"visible_client_marks":0}`)
}

func TestDeletedDataLeavesTheDisk(t *testing.T) {
	path := filepath.Join(t.TempDir(), "orbit.db")
	d, err := db.Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const marker = "SECRETMARKER"
	onDisk := func() bool {
		t.Helper()
		found := false
		for _, name := range []string{path, path + "-wal"} {
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			found = found || bytes.Contains(raw, []byte(marker))
		}
		return found
	}
	s := newServerOn(t, d)
	s.Admin("PUT", "/v1/admin/badges/1", `{"emoji_id":2,"description":"`+marker+`"}`)
	// Move the row from the WAL to the main file, so that both are covered.
	if _, err := d.Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	if !onDisk() {
		t.Fatal("the marker is not on disk, the test checks nothing")
	}
	s.Do("DELETE", "/v1/me", s.Login(1), "").Want(204, "")
	if onDisk() {
		t.Fatal("deleted data is still in the database files")
	}
}

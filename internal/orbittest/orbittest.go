// Package orbittest runs an Orbit server for tests.
package orbittest

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/storage/sqlite"
)

const AdminToken = "test-admin-token"

// Start is the server clock when a test begins.
var Start = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// Server is an Orbit server with a clock that tests move by hand.
type Server struct {
	http.Handler
	Now time.Time
	t   *testing.T
}

// OpenDB opens an in-memory database that lives as long as the test.
func OpenDB(t *testing.T) *sql.DB {
	t.Helper()
	d, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// New starts a server without rate limits. It accepts "user:<id>" as
// initData, so tests need not sign it.
func New(t *testing.T, d *sql.DB, modules ...module.Module) *Server {
	t.Helper()
	return NewWith(t, d, func(*httpapi.Deps) {}, modules...)
}

// NewWith is New with a chance to change the server's dependencies.
func NewWith(t *testing.T, d *sql.DB, change func(*httpapi.Deps), modules ...module.Module) *Server {
	t.Helper()
	clients, err := sqlite.NewClients(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Now: Start, t: t}
	deps := httpapi.Deps{
		DB:         d,
		Modules:    modules,
		Clients:    clients,
		ClientTTL:  time.Hour,
		Log:        slog.New(slog.DiscardHandler),
		AdminToken: AdminToken,
		VerifyInitData: func(raw string) (int64, error) {
			id, ok := strings.CutPrefix(raw, "user:")
			if !ok {
				return 0, errors.New("bad init data")
			}
			return strconv.ParseInt(id, 10, 64)
		},
		TokenTTL: 30 * 24 * time.Hour,
		Now:      func() time.Time { return s.Now },
	}
	change(&deps)
	h, err := httpapi.New(context.Background(), deps)
	if err != nil {
		t.Fatal(err)
	}
	s.Handler = h
	return s
}

// Response is a recorded response with assertions.
type Response struct {
	*httptest.ResponseRecorder
	t *testing.T
}

// Want fails the test unless the response has this status and body.
func (r Response) Want(status int, body string) {
	r.t.Helper()
	if got := strings.TrimSpace(r.Body.String()); r.Code != status || got != body {
		r.t.Fatalf("got %d %s\nwant %d %s", r.Code, got, status, body)
	}
}

// WantError fails the test unless the response is this API error.
func (r Response) WantError(status int, code string) {
	r.t.Helper()
	if r.Code != status || !strings.HasPrefix(r.Body.String(), `{"error":{"code":"`+code+`",`) {
		r.t.Fatalf("got %d %s, want %d %s", r.Code, r.Body, status, code)
	}
}

// Do sends a request with a bearer token, or without one if it is empty.
func (s *Server) Do(method, path, token, body string) Response {
	s.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return s.Send(r)
}

// Login returns a fresh token for userID.
func (s *Server) Login(userID int64) string {
	s.t.Helper()
	return s.LoginWith(userID, "")
}

// LoginWith logs in while sending an old token.
func (s *Server) LoginWith(userID int64, old string) string {
	s.t.Helper()
	rec := s.Do("POST", "/v1/auth/login", old, `{"init_data":"user:`+strconv.FormatInt(userID, 10)+`"}`)
	var got struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Token == "" {
		s.t.Fatalf("login: got %d %s", rec.Code, rec.Body)
	}
	return got.Token
}

// Admin sends a request with the admin token.
func (s *Server) Admin(method, path, body string) Response {
	s.t.Helper()
	return s.Do(method, path, AdminToken, body)
}

// Send sends a request built by the test.
func (s *Server) Send(r *http.Request) Response {
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, r)
	return Response{rec, s.t}
}

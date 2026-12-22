package httpapi_test

import (
	"encoding/json"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/httpapi"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

func TestLogin(t *testing.T) {
	s := newServer(t)
	rec := s.Do("POST", "/v1/auth/login", "", `{"init_data":"user:5"}`)
	var got struct {
		Token     string `json:"token"`
		UserID    int64  `json:"user_id"`
		ExpiresAt string `json:"expires_at"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != 200 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if got.UserID != 5 || got.ExpiresAt != "2027-01-21T10:00:00Z" {
		t.Fatalf("got %+v", got)
	}

	s.Do("POST", "/v1/auth/login", "", `{"init_data":"forged"}`).WantError(401, "invalid_init_data")
	s.Do("POST", "/v1/auth/login", "", `{}`).WantError(400, "invalid_request")
	// A dead old token does not get in the way of a login.
	rec = s.Do("POST", "/v1/auth/login", "orb_dead", `{"init_data":"user:5"}`)
	if rec.Code != 200 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
}

func TestSession(t *testing.T) {
	s := newServer(t)
	first := s.Login(5)
	second := s.LoginWith(5, first)
	s.Do("DELETE", "/v1/auth/session", first, "").WantError(401, "unauthorized")
	s.Do("DELETE", "/v1/auth/session", second, "").Want(204, "")
	s.Do("DELETE", "/v1/auth/session", second, "").WantError(401, "unauthorized")
	s.Do("DELETE", "/v1/auth/session", "", "").WantError(401, "unauthorized")

	expiring := s.Login(5)
	s.Now = s.Now.Add(30 * 24 * time.Hour)
	s.Do("DELETE", "/v1/auth/session", expiring, "").WantError(401, "unauthorized")
}

func TestUserRateLimit(t *testing.T) {
	d := orbittest.OpenDB(t)
	s := orbittest.NewWith(t, d, func(deps *httpapi.Deps) {
		deps.Limits.User = ratelimit.Limit{Rate: rate.Every(time.Minute), Burst: 1}
	})
	// Devices of one user share a bucket, other users do not.
	phone, tablet, other := s.Login(5), s.Login(5), s.Login(6)
	s.Do("DELETE", "/v1/auth/session", phone, "").Want(204, "")
	s.Do("DELETE", "/v1/auth/session", tablet, "").WantError(429, "rate_limited")
	s.Do("DELETE", "/v1/auth/session", other, "").Want(204, "")
}

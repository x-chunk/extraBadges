package clients_test

import (
	"testing"
	"time"

	"go.mauve.xchunk.org/orbit/internal/modules/clients"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
)

func newServer(t *testing.T) *orbittest.Server {
	t.Helper()
	d := orbittest.OpenDB(t)
	var s *orbittest.Server
	s = orbittest.New(t, d, clients.New(d, clients.Options{
		TTL: time.Hour,
		Now: func() time.Time { return s.Now },
	}))
	return s
}

func TestMark(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	marked := func(want bool) {
		t.Helper()
		body := `{"users":{}}`
		if want {
			body = `{"users":{"5":{"client":{}}}}`
		}
		s.Do("POST", "/v1/lookup", "", `{"ids":[5,6]}`).Want(200, body)
	}

	marked(false) // logging in alone sets no mark
	s.Do("DELETE", "/v1/clients/me", token, "").Want(204, "")
	marked(false)
	s.Do("PUT", "/v1/clients/me", token, "").Want(204, "")
	marked(true)
	s.Do("DELETE", "/v1/clients/me", token, "").Want(204, "")
	marked(false)
	s.Do("PUT", "/v1/clients/me", token, "").Want(204, "")
	marked(true)

	s.Now = s.Now.Add(time.Hour - time.Second)
	marked(true)
	s.Do("PUT", "/v1/clients/me", token, "").Want(204, "")
	s.Now = s.Now.Add(time.Hour - time.Second)
	marked(true)
	s.Now = s.Now.Add(time.Second)
	marked(false)
}

func TestNeedsToken(t *testing.T) {
	s := newServer(t)
	s.Do("PUT", "/v1/clients/me", "", "").WantError(401, "unauthorized")
	s.Do("DELETE", "/v1/clients/me", orbittest.AdminToken, "").WantError(401, "unauthorized")
}

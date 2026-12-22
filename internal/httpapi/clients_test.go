package httpapi_test

import (
	"testing"
	"time"
)

func TestRegisterAndHide(t *testing.T) {
	s := newServer(t)
	marked := func(want string) {
		t.Helper()
		s.Do("POST", "/v1/lookup", "", `{"ids":[5]}`).Want(200, want)
	}
	s.Do("POST", "/v1/clients/register", "", `{"init_data":"user:5"}`).Want(204, "")
	marked(`{"users":{"5":{"client":true}}}`)
	s.Do("DELETE", "/v1/clients/me", "", `{"init_data":"user:5"}`).Want(204, "")
	marked(`{"users":{}}`)
	s.Do("POST", "/v1/clients/register", "", `{"init_data":"user:5"}`).Want(204, "")
	s.Now = s.Now.Add(time.Hour)
	marked(`{"users":{}}`)
	s.Do("POST", "/v1/clients/register", "", `{"init_data":"forged"}`).WantError(401, "invalid_init_data")
}

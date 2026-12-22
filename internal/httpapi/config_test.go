package httpapi_test

import (
	"net/http/httptest"
	"testing"
)

func TestConfig(t *testing.T) {
	s := newServer(t)
	rec := s.Do("GET", "/v1/config", "", "")
	rec.Want(200, `{"modules":{"badges":{"version":1},"clients":{"mark":{"emoji_id":5368324170671202286,"text":"Mauve user"},"version":1}},"features":{},`+
		`"client_versions":{"release_url":"https://github.com/x-mauve/mauve4A/releases/latest"},`+
		`"refresh_interval_seconds":3600,"lookup":{"max_ids":100,"cache_ttl_seconds":600}}`)
	if cc := rec.Header().Get("Cache-Control"); cc != "public, max-age=300" {
		t.Fatalf("Cache-Control = %q", cc)
	}

	etag := rec.Header().Get("ETag")
	for header, status := range map[string]int{
		etag:               304,
		"W/" + etag:        304,
		`"old", ` + etag:   304,
		"*":                304,
		`"old"`:            200,
		etag[:len(etag)-1]: 200,
	} {
		r := httptest.NewRequest("GET", "/v1/config", nil)
		r.Header.Set("If-None-Match", header)
		got := s.Send(r)
		if got.Code != status || got.Header().Get("ETag") != etag || (status == 304 && got.Body.Len() != 0) {
			t.Errorf("If-None-Match %s: got %d %s", header, got.Code, got.Body)
		}
	}
}

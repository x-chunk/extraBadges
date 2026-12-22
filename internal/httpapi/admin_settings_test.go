package httpapi_test

import (
	"encoding/json"
	"strings"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/orbittest"
)

// configField returns one field of /v1/config and the ETag.
func configField(t *testing.T, s *orbittest.Server, field string) (value, etag string) {
	t.Helper()
	rec := s.Do("GET", "/v1/config", "", "")
	var got map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return string(got[field]), rec.Header().Get("ETag")
}

func TestFeatureSwitches(t *testing.T) {
	s := newServer(t)
	const (
		path = "/v1/admin/features"
		off  = `{"enabled":false,"max_version_code":10201,"note":"lrclib changed its API"}`
	)
	s.Admin("GET", path, "").Want(200, `{"features":{}}`)
	before, oldTag := configField(t, s, "features")
	if before != `{}` {
		t.Fatalf("features = %s", before)
	}

	s.Admin("PUT", path+"/player.online_lyrics", off).Want(200, off)
	s.Admin("GET", path, "").Want(200, `{"features":{"player.online_lyrics":`+off+`}}`)
	features, newTag := configField(t, s, "features")
	if features != `{"player.online_lyrics":{"enabled":false,"max_version_code":10201}}` {
		t.Fatalf("features = %s", features)
	}
	if newTag == oldTag {
		t.Fatal("the ETag did not change")
	}

	// A new switch replaces the old one as a whole.
	s.Admin("PUT", path+"/player.online_lyrics", `{"enabled":true}`).Want(200, `{"enabled":true}`)
	for range 2 {
		s.Admin("DELETE", path+"/player.online_lyrics", "").Want(204, "")
	}
	s.Admin("GET", path, "").Want(200, `{"features":{}}`)
	if _, tag := configField(t, s, "features"); tag != oldTag {
		t.Fatal("the same config has another ETag")
	}
}

func TestFeatureSwitchValidation(t *testing.T) {
	s := newServer(t)
	for _, tt := range []struct{ id, body string }{
		{"feed", `{}`},
		{"feed", `{"enabled":null}`},
		{"feed", `{"enabled":false,"min_version_code":2,"max_version_code":1}`},
		{"feed", `{"enabled":false,"min_version_code":-1}`},
		{"feed", `{"enabled":false,"max_version_code":-1}`},
		{"feed", `{"enabled":false,"reason":"x"}`},
		{"feed", `{"enabled":false,"note":"` + strings.Repeat("я", 501) + `"}`},
		{"Feed", `{"enabled":false}`},
		{"feed.", `{"enabled":false}`},
		{"feed%0A", `{"enabled":false}`},
	} {
		s.Admin("PUT", "/v1/admin/features/"+tt.id, tt.body).WantError(400, "invalid_request")
	}
	s.Admin("GET", "/v1/admin/features", "").Want(200, `{"features":{}}`)
	s.Do("PUT", "/v1/admin/features/feed", "", `{"enabled":false}`).WantError(401, "unauthorized")
}

package badges_test

import (
	"net/http"
	"strings"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/modules/badges"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
)

const seed = `{"user_id":1256738876,"emoji_id":5276360730361229322,"description":"seed"}`

func newServer(t *testing.T) *orbittest.Server {
	t.Helper()
	d := orbittest.OpenDB(t)
	s := orbittest.New(t, d, badges.New(d))
	s.Admin("POST", "/v1/admin/badges", seed).Want(http.StatusCreated, seed)
	return s
}

func TestAdminRoutes(t *testing.T) {
	long := strings.Repeat("я", 201)
	tests := []struct {
		name, method, path, body string
		status                   int
		contains                 string
	}{
		{"get", "GET", "/1256738876", "", 200, seed},
		{"get missing", "GET", "/42", "", 404, "not_found"},
		{"get bad id", "GET", "/abc", "", 400, "user_id"},
		{"get negative id", "GET", "/-1", "", 400, "user_id"},
		{"list", "GET", "", "", 200, "[" + seed + "]"},
		{"create", "POST", "", `{"user_id":5,"emoji_id":7}`, 201, `"description":""`},
		{"create trims", "POST", "", `{"user_id":5,"emoji_id":7,"description":" x "}`, 201, `"description":"x"`},
		{"create duplicate", "POST", "", seed, 409, "conflict"},
		{"create without emoji", "POST", "", `{"user_id":5}`, 400, "emoji_id"},
		{"create without user", "POST", "", `{"emoji_id":5}`, 400, "user_id"},
		{"create longest description", "POST", "", `{"user_id":5,"emoji_id":7,"description":"` + long[2:] + `"}`, 201, ""},
		{"create long description", "POST", "", `{"user_id":5,"emoji_id":7,"description":"` + long + `"}`, 400, "description"},
		{"create unknown field", "POST", "", `{"user_id":5,"emoji_id":7,"x":1}`, 400, "unknown field"},
		{"put creates", "PUT", "/9", `{"emoji_id":3,"description":"t"}`, 200, `{"user_id":9,"emoji_id":3,"description":"t"}`},
		{"put replaces", "PUT", "/1256738876", `{"emoji_id":3}`, 200, `"emoji_id":3,"description":""`},
		{"put same user", "PUT", "/9", `{"user_id":9,"emoji_id":3}`, 200, `"user_id":9`},
		{"put mismatch", "PUT", "/9", `{"user_id":8,"emoji_id":3}`, 400, "does not match"},
		{"put invalid", "PUT", "/9", `{"emoji_id":0}`, 400, "emoji_id"},
		{"patch description", "PATCH", "/1256738876", `{"description":"new"}`, 200, `"emoji_id":5276360730361229322,"description":"new"`},
		{"patch emoji", "PATCH", "/1256738876", `{"emoji_id":3}`, 200, `"emoji_id":3,"description":"seed"`},
		{"patch missing", "PATCH", "/42", `{"description":"x"}`, 404, "not_found"},
		{"patch invalid", "PATCH", "/1256738876", `{"emoji_id":0}`, 400, "emoji_id"},
		{"patch user", "PATCH", "/1256738876", `{"user_id":1}`, 400, "unknown field"},
		{"delete", "DELETE", "/1256738876", "", 204, ""},
		{"delete missing", "DELETE", "/42", "", 404, "not_found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := newServer(t).Admin(tt.method, "/v1/admin/badges"+tt.path, tt.body)
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.contains) {
				t.Fatalf("got %d %s; want %d containing %s", rec.Code, rec.Body, tt.status, tt.contains)
			}
		})
	}
}

func TestCreateLocation(t *testing.T) {
	rec := newServer(t).Admin("POST", "/v1/admin/badges", `{"user_id":77,"emoji_id":88}`)
	if loc := rec.Header().Get("Location"); loc != "/v1/admin/badges/77" {
		t.Errorf("Location = %q", loc)
	}
}

func TestLookup(t *testing.T) {
	newServer(t).Do("POST", "/v1/lookup", "", `{"ids":[1256738876,42]}`).
		Want(200, `{"users":{"1256738876":{"badge":{"emoji_id":5276360730361229322,"description":"seed"}}}}`)
}

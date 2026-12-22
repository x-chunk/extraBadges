package httpx_test

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

func TestDecode(t *testing.T) {
	const jsonType = "application/json"
	tests := []struct {
		name, contentType, body string
		want                    string // "" for success
	}{
		{"ok", jsonType, `{"n": 1}`, ""},
		{"charset", "application/json; charset=utf-8", `{"n": 1}`, ""},
		{"no content type", "", `{"n": 1}`, "unsupported_media_type: the body must be application/json"},
		{"form", "application/x-www-form-urlencoded", `n=1`, "unsupported_media_type: the body must be application/json"},
		{"unknown field", jsonType, `{"extra": true}`, `invalid_request: unknown field "extra"`},
		{"wrong type", jsonType, `{"n": "x"}`, "invalid_request: n: wrong type"},
		{"malformed", jsonType, `{`, "invalid_request: malformed JSON body"},
		{"empty", jsonType, ``, "invalid_request: malformed JSON body"},
		{"trailing data", jsonType, `{"n": 1} {}`, "invalid_request: unexpected data after the JSON body"},
		{"too large", jsonType, `{"n": ` + strings.Repeat(" ", 100) + `1}`, "payload_too_large: the body is over 64 bytes"},
		{"too large after the value", jsonType, `{"n": 1}` + strings.Repeat(" ", 100), "payload_too_large: the body is over 64 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tt.body))
			r.Header.Set("Content-Type", tt.contentType)
			var dst struct {
				N int `json:"n"`
			}
			err := httpx.Decode(httptest.NewRecorder(), r, 64, &dst)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Fatalf("err = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHandlerHidesInternalErrors(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	h := httpx.WithRequest(log, httpx.Handler(log, func(http.ResponseWriter, *http.Request) error {
		return errors.New("db down")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/secret-path", nil))

	want := `{"error":{"code":"internal","message":"internal error"}}` + "\n"
	if rec.Code != http.StatusInternalServerError || rec.Body.String() != want {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	id := rec.Header().Get("X-Request-Id")
	if len(id) != 16 || strings.Count(logs.String(), "request_id="+id) != 2 {
		t.Fatalf("request ID %q is not in both log lines:\n%s", id, &logs)
	}
	if !strings.Contains(logs.String(), "db down") || !strings.Contains(logs.String(), "status=500") {
		t.Fatalf("logs:\n%s", &logs)
	}
	if strings.Contains(logs.String(), "secret-path") {
		t.Fatalf("the raw path was logged:\n%s", &logs)
	}
}

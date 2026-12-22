package backup_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/modules/backup"
	"go.mauve.xchunk.org/orbit/internal/orbittest"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

const (
	path     = "/v1/backup"
	maxBytes = 100
	// first is the revision of a backup created at orbittest.Start.
	first = 1797933600000
)

func newServer(t *testing.T) *orbittest.Server {
	t.Helper()
	return newServerOn(t, orbittest.OpenDB(t), ratelimit.Limit{})
}

func newServerOn(t *testing.T, d *sql.DB, limit ratelimit.Limit) *orbittest.Server {
	t.Helper()
	var s *orbittest.Server
	s = orbittest.New(t, d, backup.New(d, backup.Options{
		MaxDataBytes: maxBytes,
		WriteLimit:   limit,
		Log:          slog.New(slog.DiscardHandler),
		Now:          func() time.Time { return s.Now },
	}))
	return s
}

// envelope wraps data the way Mauve 1.0 does.
func envelope(data string) string {
	return fmt.Sprintf(`{"envelope_version":1,"written_by":{"version_code":10200,"version_name":"1.0.0"},"encryption":{"scheme":"none"},"data":%q}`,
		base64.StdEncoding.EncodeToString([]byte(data)))
}

// send makes a request with one extra header, given as "Name: value".
func send(s *orbittest.Server, method, token, header, body string) orbittest.Response {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	if name, value, ok := strings.Cut(header, ": "); ok {
		r.Header.Set(name, value)
	}
	return s.Send(r)
}

func ifMatch(revision int64) string { return fmt.Sprintf(`If-Match: "%d"`, revision) }

const create = "If-None-Match: *"

func wantETag(t *testing.T, rec orbittest.Response, revision int64) {
	t.Helper()
	if got, want := rec.Header().Get("ETag"), fmt.Sprintf(`"%d"`, revision); got != want {
		t.Fatalf("ETag = %s, want %s", got, want)
	}
}

func TestLifecycle(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	other := s.Login(6)
	meta := func(revision int64, updated string, size int) string {
		return fmt.Sprintf(`{"revision":%d,"updated_at":%q,"data_bytes":%d,"envelope_version":1,`+
			`"encryption_scheme":"none","written_by":{"version_code":10200,"version_name":"1.0.0"}}`, revision, updated, size)
	}

	s.Do("GET", path, token, "").Want(404, `{"error":{"code":"not_found","message":"no backup"}}`)
	s.Do("GET", path+"/meta", token, "").WantError(404, "not_found")
	s.Do("DELETE", path, token, "").Want(204, "")

	rec := send(s, "PUT", token, create, envelope("one"))
	rec.Want(200, meta(first, "2026-12-22T10:00:00Z", 3))
	wantETag(t, rec, first)

	s.Now = s.Now.Add(90 * time.Second)
	rec = send(s, "PUT", token, ifMatch(first), envelope("second"))
	second := meta(first+1, "2026-12-22T10:01:30Z", 6)
	rec.Want(200, second)
	wantETag(t, rec, first+1)

	rec = s.Do("GET", path+"/meta", token, "")
	rec.Want(200, second)
	wantETag(t, rec, first+1)
	rec = s.Do("GET", path, token, "")
	rec.Want(200, strings.TrimSuffix(second, "}")+`,"envelope":`+envelope("second")+`}`)
	wantETag(t, rec, first+1)

	rec = send(s, "GET", token, fmt.Sprintf(`If-None-Match: "%d"`, first+1), "")
	rec.Want(304, "")
	wantETag(t, rec, first+1)
	if rec := send(s, "GET", token, fmt.Sprintf(`If-None-Match: "%d"`, first), ""); rec.Code != 200 {
		t.Fatalf("stale If-None-Match: got %d", rec.Code)
	}

	// Another user neither sees nor deletes it.
	s.Do("GET", path, other, "").WantError(404, "not_found")
	s.Do("DELETE", path, other, "").Want(204, "")
	s.Do("GET", path+"/meta", token, "").Want(200, second)

	s.Do("DELETE", path, token, "").Want(204, "")
	s.Do("GET", path, token, "").WantError(404, "not_found")
}

func TestConditionalWrites(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	put := func(header string) orbittest.Response { return send(s, "PUT", token, header, envelope("x")) }

	put("").WantError(428, "precondition_required")
	rec := put(ifMatch(7))
	rec.Want(412, `{"error":{"code":"revision_mismatch","message":"there is no backup"}}`)
	if tag := rec.Header().Get("ETag"); tag != "" {
		t.Fatalf("ETag = %s without a backup", tag)
	}
	for _, bad := range []string{`If-Match: *`, `If-Match: 7`, `If-Match: "x"`, `If-Match: "0"`, `If-Match: "-1"`,
		`If-Match: "07"`, `If-Match: "7", "8"`, `If-Match: ""7""`, `If-None-Match: "7"`} {
		if rec := put(bad); rec.Code != 400 {
			t.Errorf("%s: got %d %s", bad, rec.Code, rec.Body)
		}
	}

	if rec := put(create); rec.Code != 200 {
		t.Fatalf("create: got %d %s", rec.Code, rec.Body)
	}
	rec = put(create)
	rec.Want(412, fmt.Sprintf(`{"error":{"code":"revision_mismatch","message":"backup revision is %d"}}`, first))
	wantETag(t, rec, first)
	put(ifMatch(first+1)).WantError(412, "revision_mismatch")
	if rec := put(fmt.Sprintf(`If-Match: W/"%d"`, first)); rec.Code != 200 {
		t.Fatalf("weak tag: got %d %s", rec.Code, rec.Body)
	}

	r := httptest.NewRequest("PUT", path, strings.NewReader(envelope("x")))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("If-Match", fmt.Sprintf(`"%d"`, first+1))
	r.Header.Set("If-None-Match", "*")
	s.Send(r).WantError(400, "invalid_request")
}

// A device that remembers a deleted backup must not take the new one for it.
func TestRevisionsAreNotReused(t *testing.T) {
	for name, del := range map[string]string{"backup": path, "account": "/v1/me"} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t)
			token := s.Login(5)
			send(s, "PUT", token, create, envelope("old"))
			send(s, "PUT", token, ifMatch(first), envelope("old"))
			s.Do("DELETE", del, token, "").Want(204, "")

			s.Now = s.Now.Add(time.Second)
			token = s.Login(5)
			wantETag(t, send(s, "PUT", token, create, envelope("new")), first+1000)
			for _, old := range []int64{first, first + 1} {
				send(s, "PUT", token, ifMatch(old), envelope("old")).WantError(412, "revision_mismatch")
				if rec := send(s, "GET", token, fmt.Sprintf(`If-None-Match: "%d"`, old), ""); rec.Code != 200 {
					t.Fatalf("revision %d: got %d", old, rec.Code)
				}
			}
		})
	}
}

func TestRacingDevices(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	send(s, "PUT", token, create, envelope("x"))
	codes := make([]int, 10)
	var wg sync.WaitGroup
	for i := range codes {
		wg.Go(func() { codes[i] = send(s, "PUT", token, ifMatch(first), envelope("y")).Code })
	}
	wg.Wait()
	won := 0
	for _, code := range codes {
		switch code {
		case 200:
			won++
		case 412:
		default:
			t.Errorf("got %d", code)
		}
	}
	if won != 1 {
		t.Fatalf("%d writes won, want 1", won)
	}
}

func TestEnvelopeValidation(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	valid := envelope("x")
	const none = `{"scheme":"none"}`
	for _, tt := range []struct {
		old, new string
		status   int
		message  string
	}{
		{`"envelope_version":1,`, ``, 400, "envelope_version: must be 1"},
		{`"envelope_version":1`, `"envelope_version":2`, 400, "envelope_version: must be 1"},
		{`"envelope_version":1`, `"envelope_version":"1"`, 400, "envelope_version: wrong type"},
		{`"envelope_version":1`, `"envelope_version":1,"extra":1`, 400, "unknown field"},
		{`"written_by":{"version_code":10200,"version_name":"1.0.0"},`, ``, 400, "written_by: required"},
		{`10200`, `0`, 400, "written_by.version_code"},
		{`1.0.0`, ``, 400, "written_by.version_name"},
		{`1.0.0`, strings.Repeat("9", 65), 400, "written_by.version_name"},
		{`"encryption":` + none + `,`, ``, 400, "encryption: required"},
		{none, `null`, 400, "encryption.scheme"},
		{none, `"none"`, 400, "encryption: must be an object"},
		{none, `{}`, 400, "encryption.scheme"},
		{none, `{"Scheme":"none"}`, 400, "encryption.scheme"},
		{none, `{"scheme":"None"}`, 400, "encryption.scheme"},
		{none, `{"scheme":"-x"}`, 400, "encryption.scheme"},
		{none, `{"scheme":"none\n"}`, 400, "encryption.scheme"},
		{none, `{"scheme":"x","pad":"` + strings.Repeat("a", 2<<10) + `"}`, 413, "encryption: over 2048 bytes"},
		{`,"data":"eA=="`, ``, 400, "data: required"},
		{`eA==`, ``, 400, "data: required"},
		{`eA==`, `eA`, 400, "data: must be standard base64"},
		{`eA==`, `_-==`, 400, "data: must be standard base64"},
	} {
		if !strings.Contains(valid, tt.old) {
			t.Fatalf("%s is not in the envelope", tt.old)
		}
		rec := send(s, "PUT", token, create, strings.Replace(valid, tt.old, tt.new, 1))
		if rec.Code != tt.status || !strings.Contains(rec.Body.String(), tt.message) {
			t.Errorf("%.60s -> %.60s: got %d %s, want %d %s", tt.old, tt.new, rec.Code, rec.Body, tt.status, tt.message)
		}
	}
	s.Do("GET", path, token, "").WantError(404, "not_found")
}

func TestSizeCaps(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	send(s, "PUT", token, create, envelope(strings.Repeat("x", maxBytes+1))).
		Want(413, `{"error":{"code":"payload_too_large","message":"data: over 100 bytes"}}`)
	send(s, "PUT", token, create, envelope(strings.Repeat("x", 1<<20))).
		Want(413, `{"error":{"code":"payload_too_large","message":"the body is over 1048576 bytes"}}`)
	if rec := send(s, "PUT", token, create, envelope(strings.Repeat("x", maxBytes))); rec.Code != 200 {
		t.Fatalf("at the cap: got %d %s", rec.Code, rec.Body)
	}
}

// Mauve 1.1 will encrypt backups without a server change.
func TestKeepsUnknownEncryption(t *testing.T) {
	s := newServer(t)
	token := s.Login(5)
	const encryption = `{"scheme":"argon2id-xchacha20poly1305","kdf":{"salt":"3q2+7w==","memory_kib":65536,"big":12345678901234567890},"nonce":"AAEC"}`
	body := strings.Replace(envelope("\x00\xff"), `{"scheme":"none"}`, encryption, 1)
	if rec := send(s, "PUT", token, create, body); rec.Code != 200 {
		t.Fatalf("put: got %d %s", rec.Code, rec.Body)
	}
	rec := s.Do("GET", path, token, "")
	if got := rec.Body.String(); !strings.Contains(got, `"envelope":`+body) ||
		!strings.Contains(got, `"encryption_scheme":"argon2id-xchacha20poly1305"`) {
		t.Fatalf("got %s", got)
	}
}

func TestWriteLimit(t *testing.T) {
	s := newServerOn(t, orbittest.OpenDB(t), backup.WriteLimit)
	token := s.Login(5)
	send(s, "PUT", token, create, envelope("x"))
	for i := range int64(4) {
		if rec := send(s, "PUT", token, ifMatch(first+i), envelope("x")); rec.Code != 200 {
			t.Fatalf("write %d: got %d %s", i, rec.Code, rec.Body)
		}
	}
	rec := send(s, "PUT", token, ifMatch(first+4), envelope("x"))
	rec.WantError(429, "rate_limited")
	if got := rec.Header().Get("Retry-After"); got != "120" {
		t.Fatalf("Retry-After = %s", got)
	}
	if rec := s.Do("GET", path, token, ""); rec.Code != 200 {
		t.Fatalf("reads share the write limit: got %d", rec.Code)
	}
}

func TestAdminView(t *testing.T) {
	s := newServer(t)
	s.Admin("GET", "/v1/admin/stats", "").Want(200, `{"backup_data_bytes":0,"backups":0,"users_with_live_tokens":0}`)
	s.Admin("GET", "/v1/admin/users/5", "").Want(200, `{"backup":null,"tokens":{"live":0},"user_id":5}`)
	token := s.Login(5)
	send(s, "PUT", token, create, envelope("four"))
	send(s, "PUT", s.Login(6), create, envelope("sixsix"))
	s.Admin("GET", "/v1/admin/stats", "").Want(200, `{"backup_data_bytes":10,"backups":2,"users_with_live_tokens":2}`)
	s.Admin("GET", "/v1/admin/users/5", "").Want(200, fmt.Sprintf(`{"backup":{"revision":%d,"updated_at":"2026-12-22T10:00:00Z",`+
		`"data_bytes":4,"encryption_scheme":"none"},"tokens":{"live":1},"user_id":5}`, first))

	// Lookup is public, so it must not tell who has a backup.
	s.Do("POST", "/v1/lookup", "", `{"ids":[5]}`).Want(200, `{"users":{}}`)

	s.Do("DELETE", "/v1/me", token, "").Want(204, "")
	s.Do("GET", path, s.Login(5), "").WantError(404, "not_found")
	s.Admin("GET", "/v1/admin/stats", "").Want(200, `{"backup_data_bytes":6,"backups":1,"users_with_live_tokens":2}`)
}

func TestNeedsToken(t *testing.T) {
	s := newServer(t)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		s.Do(method, path, "", "").WantError(401, "unauthorized")
		s.Do(method, path, orbittest.AdminToken, "").WantError(401, "unauthorized")
	}
	s.Do("GET", path+"/meta", "", "").WantError(401, "unauthorized")
}

func TestDeletedBackupLeavesTheDisk(t *testing.T) {
	file := filepath.Join(t.TempDir(), "orbit.db")
	d, err := db.Open(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	const marker = "SECRETMARKER"
	onDisk := func() bool {
		t.Helper()
		found := false
		for _, name := range []string{file, file + "-wal"} {
			raw, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			found = found || bytes.Contains(raw, []byte(marker))
		}
		return found
	}
	s := newServerOn(t, d, ratelimit.Limit{})
	token := s.Login(5)
	send(s, "PUT", token, create, envelope(marker))
	if !onDisk() {
		t.Fatal("the marker is not on disk, the test checks nothing")
	}
	s.Do("DELETE", path, token, "").Want(204, "")
	if onDisk() {
		t.Fatal("the deleted backup is still in the database files")
	}
}

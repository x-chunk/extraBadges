// Package backup is the module for the cloud backup of Mauve settings: one
// opaque copy per Telegram account.
package backup

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/module"
	"go.mauve.xchunk.org/orbit/internal/ratelimit"
)

// maxBodyBytes caps the body of PUT /v1/backup.
const maxBodyBytes = 1 << 20

// WriteLimit is the backup_write group of the contract.
var WriteLimit = ratelimit.Limit{Rate: rate.Every(2 * time.Minute), Burst: 5}

// Options are the module's settings.
type Options struct {
	// MaxDataBytes caps the decoded data of one backup.
	MaxDataBytes int
	// WriteLimit is the rate limit of uploads, keyed by user ID.
	WriteLimit ratelimit.Limit
	Log        *slog.Logger
	// Now defaults to time.Now.
	Now func() time.Time
}

// Module serves settings backups.
type Module struct {
	store *store
	opts  Options
}

var _ module.Module = (*Module)(nil)

func New(db *sql.DB, opts Options) *Module {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &Module{store: &store{db: db}, opts: opts}
}

func (*Module) ID() string           { return "backup" }
func (*Module) Version() int         { return 1 }
func (*Module) Field() string        { return "backup" }
func (*Module) Migrations() []string { return migrations }

func (m *Module) Config() map[string]any {
	return map[string]any{"max_data_bytes": m.opts.MaxDataBytes}
}

// Lookup shows nothing: whether someone has a backup is their own business.
func (*Module) Lookup(context.Context, []int64) (map[int64]any, error) { return nil, nil }

func (m *Module) User(ctx context.Context, userID int64) (any, error) {
	b, err := m.store.meta(ctx, userID)
	if errors.Is(err, errNone) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return struct {
		Revision         int64     `json:"revision"`
		UpdatedAt        time.Time `json:"updated_at"`
		DataBytes        int64     `json:"data_bytes"`
		EncryptionScheme string    `json:"encryption_scheme"`
	}{b.Revision, b.UpdatedAt, b.DataBytes, b.EncryptionScheme}, nil
}

func (m *Module) Stats(ctx context.Context) (map[string]int64, error) {
	count, dataBytes, err := m.store.totals(ctx)
	return map[string]int64{"backups": count, "backup_data_bytes": dataBytes}, err
}

func (*Module) DeleteUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM backups WHERE user_id = ?`, userID)
	return err
}

func (m *Module) Routes() []module.Route {
	return []module.Route{
		{Pattern: "GET /v1/backup/meta", Access: module.User, Handler: m.getMeta},
		{Pattern: "GET /v1/backup", Access: module.User, Handler: m.get},
		{Pattern: "PUT /v1/backup", Access: module.User, Handler: m.put, Limit: m.opts.WriteLimit},
		{Pattern: "DELETE /v1/backup", Access: module.User, Handler: m.remove},
	}
}

func (m *Module) getMeta(w http.ResponseWriter, r *http.Request) error {
	b, err := m.store.meta(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		return apiError(w, err)
	}
	setETag(w, b.Revision)
	return httpx.WriteJSON(w, http.StatusOK, b)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) error {
	b, err := m.store.get(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		return apiError(w, err)
	}
	setETag(w, b.Revision)
	if httpx.NotModified(r, etag(b.Revision)) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	data := base64.StdEncoding.EncodeToString(b.data)
	return httpx.WriteJSON(w, http.StatusOK, struct {
		meta
		Envelope envelope `json:"envelope"`
	}{b.meta, envelope{
		Version:    b.EnvelopeVersion,
		WrittenBy:  &b.WrittenBy,
		Encryption: json.RawMessage(b.encryption),
		Data:       &data,
	}})
}

func (m *Module) put(w http.ResponseWriter, r *http.Request) error {
	base, err := baseRevision(r)
	if err != nil {
		return err
	}
	var e envelope
	if err := httpx.Decode(w, r, maxBodyBytes, &e); err != nil {
		return err
	}
	b, err := e.open(m.opts.MaxDataBytes)
	if err != nil {
		return err
	}
	saved, err := m.store.put(r.Context(), httpx.UserID(r.Context()), base, b, m.opts.Now())
	if err != nil {
		return apiError(w, err)
	}
	setETag(w, saved.Revision)
	return httpx.WriteJSON(w, http.StatusOK, saved)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) error {
	deleted, err := m.store.remove(r.Context(), httpx.UserID(r.Context()))
	if err != nil {
		return err
	}
	if deleted {
		// The backup is gone either way, and the next checkpoint will catch up.
		if err := db.FlushDeleted(context.WithoutCancel(r.Context()), m.store.db); err != nil {
			m.opts.Log.Warn("a deleted backup may linger in the WAL", "request_id", httpx.RequestID(r.Context()), "err", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// baseRevision returns the revision a write builds on, or 0 for a write that
// creates the backup.
func baseRevision(r *http.Request) (int64, error) {
	match, noneMatch := r.Header.Values("If-Match"), r.Header.Values("If-None-Match")
	switch {
	case len(match) == 0 && len(noneMatch) == 0:
		return 0, httpx.PreconditionRequired("send If-Match with the current revision, or If-None-Match: * to create")
	case len(match)+len(noneMatch) > 1:
		return 0, httpx.InvalidRequest("send a single If-Match or If-None-Match header")
	case len(noneMatch) == 1:
		if strings.TrimSpace(noneMatch[0]) != "*" {
			return 0, httpx.InvalidRequest("If-None-Match: only * is supported")
		}
		return 0, nil
	}
	// Proxies that compress a response mark its tag as weak.
	tag := strings.TrimPrefix(strings.TrimSpace(match[0]), "W/")
	revision, err := strconv.ParseInt(strings.Trim(tag, `"`), 10, 64)
	if err != nil || revision <= 0 || tag != etag(revision) {
		return 0, httpx.InvalidRequest("If-Match: must be a quoted revision")
	}
	return revision, nil
}

func etag(revision int64) string { return `"` + strconv.FormatInt(revision, 10) + `"` }

func setETag(w http.ResponseWriter, revision int64) { w.Header().Set("ETag", etag(revision)) }

// apiError turns what the store reports into responses of the contract.
func apiError(w http.ResponseWriter, err error) error {
	if errors.Is(err, errNone) {
		return httpx.NotFound(errNone.Error())
	}
	var mismatch *mismatchError
	if errors.As(err, &mismatch) {
		if mismatch.current != 0 {
			setETag(w, mismatch.current)
		}
		return httpx.RevisionMismatch(mismatch.Error())
	}
	return err
}

// Package clients is the module for the client mark: "this user runs Mauve".
package clients

import (
	"context"
	"database/sql"
	"net/http"
	"time"

	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/module"
)

// Mark is the icon and text shared by every client mark.
type Mark struct {
	EmojiID int64  `json:"emoji_id,omitempty"`
	Text    string `json:"text"`
}

// Options are the module's settings.
type Options struct {
	// TTL is how long a mark stays visible without renewal.
	TTL  time.Duration
	Mark Mark
	// Now defaults to time.Now.
	Now func() time.Time
}

// Module serves client marks.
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

func (*Module) ID() string           { return "clients" }
func (*Module) Version() int         { return 1 }
func (*Module) Field() string        { return "client" }
func (*Module) Migrations() []string { return migrations }

func (m *Module) Config() map[string]any { return map[string]any{"mark": m.opts.Mark} }

func (m *Module) Lookup(ctx context.Context, ids []int64) (map[int64]any, error) {
	visible, err := m.store.visible(ctx, ids, m.cutoff())
	if err != nil {
		return nil, err
	}
	out := make(map[int64]any, len(visible))
	for _, id := range visible {
		out[id] = struct{}{}
	}
	return out, nil
}

// cutoff is the time after which a mark must have been renewed to be visible.
func (m *Module) cutoff() time.Time { return m.opts.Now().Add(-m.opts.TTL) }

func (m *Module) User(ctx context.Context, userID int64) (any, error) {
	c, err := m.store.get(ctx, userID)
	if c == nil || err != nil {
		return nil, err
	}
	return struct {
		LastSeen time.Time `json:"last_seen"`
		Hidden   bool      `json:"hidden"`
		Visible  bool      `json:"visible"`
	}{c.lastSeen, c.hidden, !c.hidden && c.lastSeen.Unix() > m.cutoff().Unix()}, nil
}

func (m *Module) Stats(ctx context.Context) (map[string]int64, error) {
	n, err := m.store.countVisible(ctx, m.cutoff())
	return map[string]int64{"visible_client_marks": n}, err
}

func (*Module) DeleteUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM clients WHERE user_id = ?`, userID)
	return err
}

func (m *Module) Routes() []module.Route {
	return []module.Route{
		{Pattern: "PUT /v1/clients/me", Access: module.User, Handler: m.show},
		{Pattern: "DELETE /v1/clients/me", Access: module.User, Handler: m.hide},
	}
}

func (m *Module) show(w http.ResponseWriter, r *http.Request) error {
	if err := m.store.touch(r.Context(), httpx.UserID(r.Context()), m.opts.Now()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (m *Module) hide(w http.ResponseWriter, r *http.Request) error {
	if err := m.store.hide(r.Context(), httpx.UserID(r.Context())); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

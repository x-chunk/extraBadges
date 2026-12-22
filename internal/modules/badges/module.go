package badges

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/module"
)

// Module serves badges.
type Module struct {
	store *Store
}

var _ module.Module = (*Module)(nil)

func New(db *sql.DB) *Module { return &Module{store: &Store{db: db}} }

func (*Module) ID() string             { return "badges" }
func (*Module) Version() int           { return 1 }
func (*Module) Config() map[string]any { return nil }
func (*Module) Field() string          { return "badge" }
func (*Module) Migrations() []string   { return migrations }

func (m *Module) Lookup(ctx context.Context, ids []int64) (map[int64]any, error) {
	badges, err := m.store.GetMany(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]any, len(badges))
	for id, b := range badges {
		out[id] = b.look
	}
	return out, nil
}

func (m *Module) User(ctx context.Context, userID int64) (any, error) {
	b, err := m.store.Get(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return b.look, nil
}

func (m *Module) Stats(ctx context.Context) (map[string]int64, error) {
	n, err := m.store.Count(ctx)
	return map[string]int64{"badges": n}, err
}

func (*Module) DeleteUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	_, err := tx.ExecContext(ctx, `DELETE FROM badges WHERE user_id = ?`, userID)
	return err
}

func (m *Module) Routes() []module.Route {
	return []module.Route{
		{Pattern: "GET /v1/admin/badges", Access: module.Admin, Handler: m.list},
		{Pattern: "POST /v1/admin/badges", Access: module.Admin, Handler: m.create},
		{Pattern: "GET /v1/admin/badges/{user_id}", Access: module.Admin, Handler: m.get},
		{Pattern: "PUT /v1/admin/badges/{user_id}", Access: module.Admin, Handler: m.put},
		{Pattern: "PATCH /v1/admin/badges/{user_id}", Access: module.Admin, Handler: m.patch},
		{Pattern: "DELETE /v1/admin/badges/{user_id}", Access: module.Admin, Handler: m.delete},
	}
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	badges, err := m.store.List(r.Context())
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, badges)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) error {
	var b Badge
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &b); err != nil {
		return err
	}
	if err := b.normalize(); err != nil {
		return err
	}
	if err := m.store.Create(r.Context(), b); err != nil {
		return apiError(err)
	}
	w.Header().Set("Location", "/v1/admin/badges/"+strconv.FormatInt(b.UserID, 10))
	return httpx.WriteJSON(w, http.StatusCreated, b)
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	b, err := m.store.Get(r.Context(), id)
	if err != nil {
		return apiError(err)
	}
	return httpx.WriteJSON(w, http.StatusOK, b)
}

func (m *Module) put(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	var b Badge
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &b); err != nil {
		return err
	}
	if b.UserID != 0 && b.UserID != id {
		return httpx.InvalidRequest("user_id: does not match the path")
	}
	b.UserID = id
	if err := b.normalize(); err != nil {
		return err
	}
	if err := m.store.Upsert(r.Context(), b); err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, b)
}

func (m *Module) patch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	var p struct {
		EmojiID     *int64  `json:"emoji_id"`
		Description *string `json:"description"`
	}
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &p); err != nil {
		return err
	}
	b, err := m.store.Get(r.Context(), id)
	if err != nil {
		return apiError(err)
	}
	if p.EmojiID != nil {
		b.EmojiID = *p.EmojiID
	}
	if p.Description != nil {
		b.Description = *p.Description
	}
	if err := b.normalize(); err != nil {
		return err
	}
	if err := m.store.Update(r.Context(), b); err != nil {
		return apiError(err)
	}
	return httpx.WriteJSON(w, http.StatusOK, b)
}

func (m *Module) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	if err := m.store.Delete(r.Context(), id); err != nil {
		return apiError(err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func apiError(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return httpx.NotFound(err.Error())
	case errors.Is(err, ErrAlreadyExists):
		return httpx.Conflict(err.Error())
	}
	return err
}

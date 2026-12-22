package httpapi

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"net/http"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpx"
)

// deleteMe erases everything about the caller, this request's token included.
func (s *server) deleteMe(w http.ResponseWriter, r *http.Request) error {
	return s.deleteUser(w, r, httpx.UserID(r.Context()))
}

func (s *server) adminDeleteUser(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	return s.deleteUser(w, r, id)
}

// deleteUser covers disabled modules too: their data is still there.
func (s *server) deleteUser(w http.ResponseWriter, r *http.Request, userID int64) error {
	err := db.InTx(r.Context(), s.DB, func(ctx context.Context, tx *sql.Tx) error {
		for _, m := range s.Modules {
			if err := m.DeleteUser(ctx, tx, userID); err != nil {
				return fmt.Errorf("delete user from %s: %w", m.ID(), err)
			}
		}
		return s.tokens.DeleteUser(ctx, tx, userID)
	})
	if err != nil {
		return err
	}
	// The user is gone either way, and the next checkpoint will catch up.
	if err := db.FlushDeleted(context.WithoutCancel(r.Context()), s.DB); err != nil {
		s.Log.Warn("deleted data may linger in the WAL", "request_id", httpx.RequestID(r.Context()), "err", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// adminGetUser collects what each module holds about a user.
func (s *server) adminGetUser(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathUserID(r)
	if err != nil {
		return err
	}
	live, err := s.tokens.CountLive(r.Context(), id)
	if err != nil {
		return err
	}
	out := map[string]any{"user_id": id, "tokens": map[string]int64{"live": live}}
	for _, m := range s.Modules {
		if out[m.Field()], err = m.User(r.Context(), id); err != nil {
			return err
		}
	}
	return httpx.WriteJSON(w, http.StatusOK, out)
}

func (s *server) adminStats(w http.ResponseWriter, r *http.Request) error {
	users, err := s.tokens.CountUsers(r.Context())
	if err != nil {
		return err
	}
	out := map[string]int64{"users_with_live_tokens": users}
	for _, m := range s.Modules {
		stats, err := m.Stats(r.Context())
		if err != nil {
			return err
		}
		maps.Copy(out, stats)
	}
	return httpx.WriteJSON(w, http.StatusOK, out)
}

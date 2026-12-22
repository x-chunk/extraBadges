package httpapi

import (
	"context"
	"database/sql"
	"fmt"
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
	w.WriteHeader(http.StatusNoContent)
	return nil
}

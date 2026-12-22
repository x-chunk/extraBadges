package backup

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/settings"
)

// Append only: never edit a migration that has shipped.
var migrations = []string{
	// data goes last, so that reading the other columns never loads it.
	`CREATE TABLE backups (
		user_id           INTEGER PRIMARY KEY,
		revision          INTEGER NOT NULL,
		updated_at        INTEGER NOT NULL,
		envelope_version  INTEGER NOT NULL,
		version_code      INTEGER NOT NULL,
		version_name      TEXT    NOT NULL,
		encryption_scheme TEXT    NOT NULL,
		data_bytes        INTEGER NOT NULL,
		encryption        BLOB    NOT NULL,
		data              BLOB    NOT NULL
	)`,
}

// meta describes a backup without its content.
type meta struct {
	Revision         int64            `json:"revision"`
	UpdatedAt        time.Time        `json:"updated_at"`
	DataBytes        int64            `json:"data_bytes"`
	EnvelopeVersion  int              `json:"envelope_version"`
	EncryptionScheme string           `json:"encryption_scheme"`
	WrittenBy        settings.Version `json:"written_by"`
}

type record struct {
	meta
	encryption []byte
	data       []byte
}

// errNone means that the user has no backup.
var errNone = errors.New("no backup")

// mismatchError is a write whose condition does not hold. current is the
// revision in the way, or 0 if there is no backup.
type mismatchError struct{ current int64 }

func (e *mismatchError) Error() string {
	if e.current == 0 {
		return "there is no backup"
	}
	return fmt.Sprintf("backup revision is %d", e.current)
}

// store keeps one backup per user in SQLite.
type store struct {
	db *sql.DB
}

const metaColumns = `revision, updated_at, data_bytes, envelope_version, encryption_scheme, version_code, version_name`

func (m *meta) scan(row *sql.Row, rest ...any) error {
	var updatedAt int64
	err := row.Scan(append([]any{&m.Revision, &updatedAt, &m.DataBytes, &m.EnvelopeVersion,
		&m.EncryptionScheme, &m.WrittenBy.Code, &m.WrittenBy.Name}, rest...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return errNone
	}
	if err != nil {
		return fmt.Errorf("get backup: %w", err)
	}
	m.UpdatedAt = time.Unix(updatedAt, 0).UTC()
	return nil
}

// meta returns errNone if the user has no backup.
func (s *store) meta(ctx context.Context, userID int64) (meta, error) {
	var m meta
	err := m.scan(s.db.QueryRowContext(ctx, `SELECT `+metaColumns+` FROM backups WHERE user_id = ?`, userID))
	return m, err
}

// get returns errNone if the user has no backup.
func (s *store) get(ctx context.Context, userID int64) (record, error) {
	var r record
	row := s.db.QueryRowContext(ctx, `SELECT `+metaColumns+`, encryption, data FROM backups WHERE user_id = ?`, userID)
	err := r.scan(row, &r.encryption, &r.data)
	return r, err
}

// put saves r if the user's backup is still at revision base, where 0 means
// that there is none. Otherwise it returns a *mismatchError.
func (s *store) put(ctx context.Context, userID, base int64, r record, now time.Time) (meta, error) {
	err := db.InTx(ctx, s.db, func(ctx context.Context, tx *sql.Tx) error {
		var current int64
		err := tx.QueryRowContext(ctx, `SELECT revision FROM backups WHERE user_id = ?`, userID).Scan(&current)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("get backup revision: %w", err)
		}
		if current != base {
			return &mismatchError{current}
		}
		r.Revision = current + 1
		if current == 0 {
			// Counting from 1 would bring back the revisions of a deleted
			// backup, and a device that remembers one could overwrite the new
			// backup unseen. The clock is ahead of any count of past writes.
			r.Revision = now.UnixMilli()
		}
		_, err = tx.ExecContext(ctx, `
			INSERT OR REPLACE INTO backups (user_id, `+metaColumns+`, encryption, data)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			userID, r.Revision, now.Unix(), r.DataBytes, r.EnvelopeVersion, r.EncryptionScheme,
			r.WrittenBy.Code, r.WrittenBy.Name, r.encryption, r.data)
		if err != nil {
			return fmt.Errorf("put backup: %w", err)
		}
		return nil
	})
	if err != nil {
		return meta{}, err
	}
	r.UpdatedAt = time.Unix(now.Unix(), 0).UTC()
	return r.meta, nil
}

// remove reports whether there was a backup to delete.
func (s *store) remove(ctx context.Context, userID int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM backups WHERE user_id = ?`, userID)
	if err != nil {
		return false, fmt.Errorf("delete backup: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("delete backup: %w", err)
	}
	return n > 0, nil
}

// totals returns the number of backups and the size of their data.
func (s *store) totals(ctx context.Context) (count, dataBytes int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(data_bytes), 0) FROM backups`).Scan(&count, &dataBytes)
	if err != nil {
		return 0, 0, fmt.Errorf("count backups: %w", err)
	}
	return count, dataBytes, nil
}

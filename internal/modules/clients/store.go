package clients

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Append only: never edit a migration that has shipped.
var migrations = []string{
	`CREATE TABLE clients (
		user_id   INTEGER PRIMARY KEY,
		last_seen TEXT    NOT NULL,
		hidden    INTEGER NOT NULL DEFAULT 0
	)`,
	// Unix time instead of text, so that SQL can compare it.
	`CREATE TABLE clients_new (
		user_id   INTEGER PRIMARY KEY,
		last_seen INTEGER NOT NULL,
		hidden    INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO clients_new SELECT user_id, unixepoch(last_seen), hidden FROM clients;
	DROP TABLE clients;
	ALTER TABLE clients_new RENAME TO clients`,
}

// store keeps client marks in SQLite.
type store struct {
	db *sql.DB
}

// touch shows the user's mark and renews it.
func (s *store) touch(ctx context.Context, userID int64, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO clients (user_id, last_seen, hidden) VALUES (?, ?, 0)
		ON CONFLICT(user_id) DO UPDATE SET last_seen = excluded.last_seen, hidden = 0`,
		userID, now.Unix())
	if err != nil {
		return fmt.Errorf("touch client: %w", err)
	}
	return nil
}

// hide hides the user's mark; it is a no-op for unknown users.
func (s *store) hide(ctx context.Context, userID int64) error {
	if _, err := s.db.ExecContext(ctx, `UPDATE clients SET hidden = 1 WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("hide client: %w", err)
	}
	return nil
}

type client struct {
	lastSeen time.Time
	hidden   bool
}

// get returns the user's record, or nil if there is none.
func (s *store) get(ctx context.Context, userID int64) (*client, error) {
	var (
		c        client
		lastSeen int64
	)
	err := s.db.QueryRowContext(ctx, `SELECT last_seen, hidden FROM clients WHERE user_id = ?`, userID).
		Scan(&lastSeen, &c.hidden)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get client: %w", err)
	}
	c.lastSeen = time.Unix(lastSeen, 0).UTC()
	return &c, nil
}

func (s *store) countVisible(ctx context.Context, cutoff time.Time) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM clients WHERE hidden = 0 AND last_seen > ?`, cutoff.Unix()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count clients: %w", err)
	}
	return n, nil
}

// visible returns which of ids have a mark renewed after cutoff.
func (s *store) visible(ctx context.Context, ids []int64, cutoff time.Time) ([]int64, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	args := []any{cutoff.Unix()}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT user_id FROM clients
		WHERE hidden = 0 AND last_seen > ? AND user_id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("get clients: %w", err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan client: %w", err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get clients: %w", err)
	}
	return out, nil
}

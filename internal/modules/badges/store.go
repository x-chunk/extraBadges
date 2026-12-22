package badges

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// Append only: never edit a migration that has shipped.
var migrations = []string{
	`CREATE TABLE badges (
		user_id    INTEGER PRIMARY KEY,
		emoji_id   INTEGER NOT NULL,
		title      TEXT    NOT NULL,
		created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
		updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
	)`,
	`ALTER TABLE badges RENAME COLUMN title TO description`,
}

// Store keeps badges in SQLite.
type Store struct {
	db *sql.DB
}

func (s *Store) Get(ctx context.Context, userID int64) (Badge, error) {
	var b Badge
	err := s.db.QueryRowContext(ctx,
		`SELECT user_id, emoji_id, description FROM badges WHERE user_id = ?`, userID,
	).Scan(&b.UserID, &b.EmojiID, &b.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return Badge{}, ErrNotFound
	}
	if err != nil {
		return Badge{}, fmt.Errorf("get badge: %w", err)
	}
	return b, nil
}

// GetMany returns the badges that exist among ids.
func (s *Store) GetMany(ctx context.Context, ids []int64) (map[int64]Badge, error) {
	out := make(map[int64]Badge, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.Repeat("?,", len(ids)-1) + "?"
	rows, err := s.db.QueryContext(ctx,
		`SELECT user_id, emoji_id, description FROM badges WHERE user_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("get badges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b Badge
		if err := rows.Scan(&b.UserID, &b.EmojiID, &b.Description); err != nil {
			return nil, fmt.Errorf("scan badge: %w", err)
		}
		out[b.UserID] = b
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get badges: %w", err)
	}
	return out, nil
}

func (s *Store) List(ctx context.Context) ([]Badge, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT user_id, emoji_id, description FROM badges ORDER BY user_id`)
	if err != nil {
		return nil, fmt.Errorf("list badges: %w", err)
	}
	defer rows.Close()
	out := []Badge{}
	for rows.Next() {
		var b Badge
		if err := rows.Scan(&b.UserID, &b.EmojiID, &b.Description); err != nil {
			return nil, fmt.Errorf("scan badge: %w", err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list badges: %w", err)
	}
	return out, nil
}

func (s *Store) Count(ctx context.Context) (int64, error) {
	var n int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM badges`).Scan(&n); err != nil {
		return 0, fmt.Errorf("count badges: %w", err)
	}
	return n, nil
}

func (s *Store) Create(ctx context.Context, b Badge) error {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO badges (user_id, emoji_id, description) VALUES (?, ?, ?) ON CONFLICT(user_id) DO NOTHING`,
		b.UserID, b.EmojiID, b.Description)
	if err != nil {
		return fmt.Errorf("create badge: %w", err)
	}
	return expectOne(res, ErrAlreadyExists)
}

func (s *Store) Upsert(ctx context.Context, b Badge) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO badges (user_id, emoji_id, description) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET
			emoji_id    = excluded.emoji_id,
			description = excluded.description,
			updated_at  = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`,
		b.UserID, b.EmojiID, b.Description)
	if err != nil {
		return fmt.Errorf("upsert badge: %w", err)
	}
	return nil
}

// Update replaces an existing badge.
func (s *Store) Update(ctx context.Context, b Badge) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE badges SET emoji_id = ?, description = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		WHERE user_id = ?`,
		b.EmojiID, b.Description, b.UserID)
	if err != nil {
		return fmt.Errorf("update badge: %w", err)
	}
	return expectOne(res, ErrNotFound)
}

func (s *Store) Delete(ctx context.Context, userID int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM badges WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("delete badge: %w", err)
	}
	return expectOne(res, ErrNotFound)
}

func expectOne(res sql.Result, errIfNone error) error {
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected: %w", err)
	}
	if n == 0 {
		return errIfNone
	}
	return nil
}

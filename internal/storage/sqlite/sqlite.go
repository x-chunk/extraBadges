// Package sqlite provides a SQLite-backed badge repository.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"go.mauve.xchunk.org/orbit/internal/badge"
	"go.mauve.xchunk.org/orbit/internal/db"
)

// Append only: never edit a migration that has shipped.
var (
	badgeMigrations = []string{
		`CREATE TABLE badges (
			user_id    INTEGER PRIMARY KEY,
			emoji_id   INTEGER NOT NULL,
			title      TEXT    NOT NULL,
			created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
			updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))
		)`,
		`ALTER TABLE badges RENAME COLUMN title TO description`,
	}
	clientMigrations = []string{
		`CREATE TABLE clients (
			user_id   INTEGER PRIMARY KEY,
			last_seen TEXT    NOT NULL,
			hidden    INTEGER NOT NULL DEFAULT 0
		)`,
	}
)

type Repository struct {
	db *sql.DB
}

var _ badge.Repository = (*Repository)(nil)

// Open opens (or creates) the database at path and applies the schema.
// Use ":memory:" for an ephemeral database.
func Open(ctx context.Context, path string) (*Repository, error) {
	d, err := db.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	if err := errors.Join(
		db.Migrate(ctx, d, "badges", badgeMigrations),
		db.Migrate(ctx, d, "clients", clientMigrations),
	); err != nil {
		d.Close()
		return nil, err
	}
	return &Repository{db: d}, nil
}

func (r *Repository) Close() error {
	return r.db.Close()
}

func (r *Repository) Get(ctx context.Context, userID int64) (badge.Badge, error) {
	var b badge.Badge
	err := r.db.QueryRowContext(ctx,
		`SELECT user_id, emoji_id, description FROM badges WHERE user_id = ?`, userID,
	).Scan(&b.UserID, &b.EmojiID, &b.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return badge.Badge{}, badge.ErrNotFound
	}
	if err != nil {
		return badge.Badge{}, fmt.Errorf("get badge: %w", err)
	}
	return b, nil
}

func (r *Repository) GetMany(ctx context.Context, ids []int64) (map[int64]badge.Badge, error) {
	out := make(map[int64]badge.Badge, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.Repeat("?,", len(ids)-1) + "?"
	rows, err := r.db.QueryContext(ctx,
		`SELECT user_id, emoji_id, description FROM badges WHERE user_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("get badges: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var b badge.Badge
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

func (r *Repository) List(ctx context.Context) ([]badge.Badge, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT user_id, emoji_id, description FROM badges ORDER BY user_id`)
	if err != nil {
		return nil, fmt.Errorf("list badges: %w", err)
	}
	defer rows.Close()
	out := []badge.Badge{}
	for rows.Next() {
		var b badge.Badge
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

func (r *Repository) Create(ctx context.Context, b badge.Badge) error {
	res, err := r.db.ExecContext(ctx,
		`INSERT INTO badges (user_id, emoji_id, description) VALUES (?, ?, ?) ON CONFLICT(user_id) DO NOTHING`,
		b.UserID, b.EmojiID, b.Description)
	if err != nil {
		return fmt.Errorf("create badge: %w", err)
	}
	return expectOne(res, badge.ErrAlreadyExists)
}

func (r *Repository) Upsert(ctx context.Context, b badge.Badge) error {
	_, err := r.db.ExecContext(ctx, `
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

func (r *Repository) Update(ctx context.Context, b badge.Badge) error {
	res, err := r.db.ExecContext(ctx, `
		UPDATE badges SET emoji_id = ?, description = ?, updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
		WHERE user_id = ?`,
		b.EmojiID, b.Description, b.UserID)
	if err != nil {
		return fmt.Errorf("update badge: %w", err)
	}
	return expectOne(res, badge.ErrNotFound)
}

func (r *Repository) Delete(ctx context.Context, userID int64) error {
	res, err := r.db.ExecContext(ctx, `DELETE FROM badges WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("delete badge: %w", err)
	}
	return expectOne(res, badge.ErrNotFound)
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

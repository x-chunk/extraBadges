// Package auth issues and checks Orbit tokens. A token stands for one
// Telegram account that proved itself with initData.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"go.mauve.xchunk.org/orbit/internal/db"
)

// ErrInvalidToken means the token is unknown, revoked or expired.
var ErrInvalidToken = errors.New("invalid token")

// maxLiveTokens is how many tokens a user may hold; the oldest go first.
const maxLiveTokens = 20

// Append only: never edit a migration that has shipped.
var migrations = []string{
	`CREATE TABLE tokens (
		id         INTEGER PRIMARY KEY,
		hash       BLOB    NOT NULL UNIQUE,
		user_id    INTEGER NOT NULL,
		expires_at INTEGER NOT NULL
	);
	CREATE INDEX tokens_user_id ON tokens (user_id);
	CREATE INDEX tokens_expires_at ON tokens (expires_at)`,
}

// Tokens stores the hashes of live tokens in SQLite.
type Tokens struct {
	db  *sql.DB
	ttl time.Duration
	now func() time.Time
}

// NewTokens migrates and returns the token store.
func NewTokens(ctx context.Context, d *sql.DB, ttl time.Duration, now func() time.Time) (*Tokens, error) {
	if err := db.Migrate(ctx, d, "tokens", migrations); err != nil {
		return nil, err
	}
	return &Tokens{db: d, ttl: ttl, now: now}, nil
}

// Issue creates a token for userID. If old is a live token of the same user,
// the new one replaces it.
func (t *Tokens) Issue(ctx context.Context, userID int64, old string) (token string, expires time.Time, err error) {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret) // never fails, see crypto/rand
	token = "orb_" + base64.RawURLEncoding.EncodeToString(secret)
	now := t.now()
	expires = now.Add(t.ttl).UTC().Truncate(time.Second)

	err = db.InTx(ctx, t.db, func(ctx context.Context, tx *sql.Tx) error {
		// Logins are rare enough to sweep expired tokens of all users here.
		if _, err := tx.ExecContext(ctx, `DELETE FROM tokens WHERE expires_at <= ?`, now.Unix()); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tokens WHERE hash = ? AND user_id = ?`, hash(old), userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO tokens (hash, user_id, expires_at) VALUES (?, ?, ?)`,
			hash(token), userID, expires.Unix())
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `
			DELETE FROM tokens WHERE id IN (
				SELECT id FROM tokens WHERE user_id = ? ORDER BY id DESC LIMIT -1 OFFSET ?
			)`, userID, maxLiveTokens)
		return err
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("issue token: %w", err)
	}
	return token, expires, nil
}

// UserID returns the user a live token belongs to.
func (t *Tokens) UserID(ctx context.Context, token string) (int64, error) {
	var id int64
	err := t.db.QueryRowContext(ctx, `SELECT user_id FROM tokens WHERE hash = ? AND expires_at > ?`,
		hash(token), t.now().Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrInvalidToken
	}
	if err != nil {
		return 0, fmt.Errorf("check token: %w", err)
	}
	return id, nil
}

// Revoke makes token stop working.
func (t *Tokens) Revoke(ctx context.Context, token string) error {
	if _, err := t.db.ExecContext(ctx, `DELETE FROM tokens WHERE hash = ?`, hash(token)); err != nil {
		return fmt.Errorf("revoke token: %w", err)
	}
	return nil
}

// CountLive returns how many live tokens a user has.
func (t *Tokens) CountLive(ctx context.Context, userID int64) (int64, error) {
	var n int64
	err := t.db.QueryRowContext(ctx, `SELECT count(*) FROM tokens WHERE user_id = ? AND expires_at > ?`,
		userID, t.now().Unix()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count tokens: %w", err)
	}
	return n, nil
}

// CountUsers returns how many users have a live token.
func (t *Tokens) CountUsers(ctx context.Context) (int64, error) {
	var n int64
	err := t.db.QueryRowContext(ctx, `SELECT count(DISTINCT user_id) FROM tokens WHERE expires_at > ?`,
		t.now().Unix()).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count users: %w", err)
	}
	return n, nil
}

// DeleteUser revokes every token of a user as part of tx.
func (t *Tokens) DeleteUser(ctx context.Context, tx *sql.Tx, userID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("revoke tokens: %w", err)
	}
	return nil
}

// hash is unsalted on purpose: a token is 256 random bits, and the hash has
// to be looked up.
func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

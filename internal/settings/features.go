// Package settings stores what the admin tells all clients through
// /v1/config: feature switches and supported client versions.
package settings

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"unicode/utf8"

	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/httpx"
)

// Append only: never edit a migration that has shipped.
var migrations = []string{
	`CREATE TABLE features (
		id               TEXT    PRIMARY KEY,
		enabled          INTEGER NOT NULL,
		min_version_code INTEGER,
		max_version_code INTEGER,
		note             TEXT    NOT NULL DEFAULT ''
	)`,
	`CREATE TABLE client_versions (
		id    INTEGER PRIMARY KEY CHECK (id = 1),
		value TEXT    NOT NULL -- ClientVersions as JSON
	)`,
}

// Store keeps the settings in SQLite.
type Store struct {
	db *sql.DB
}

// New migrates and returns the settings store.
func New(ctx context.Context, d *sql.DB) (*Store, error) {
	if err := db.Migrate(ctx, d, "settings", migrations); err != nil {
		return nil, err
	}
	return &Store{db: d}, nil
}

const maxNote = 500

var featureID = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)

// Switch overrides a client feature, optionally only for some versions.
type Switch struct {
	Enabled        bool   `json:"enabled"`
	MinVersionCode *int64 `json:"min_version_code,omitempty"`
	MaxVersionCode *int64 `json:"max_version_code,omitempty"`
	// Note is for the admin and is never sent to clients.
	Note string `json:"note,omitempty"`
}

func (s Switch) validate(id string) error {
	switch {
	case !featureID.MatchString(id):
		return httpx.InvalidRequest("feature_id: malformed")
	case s.MinVersionCode != nil && *s.MinVersionCode < 0:
		return httpx.InvalidRequest("min_version_code: must not be negative")
	case s.MaxVersionCode != nil && *s.MaxVersionCode < 0:
		return httpx.InvalidRequest("max_version_code: must not be negative")
	case s.MinVersionCode != nil && s.MaxVersionCode != nil && *s.MaxVersionCode < *s.MinVersionCode:
		return httpx.InvalidRequest("max_version_code: below min_version_code")
	case utf8.RuneCountInString(s.Note) > maxNote:
		return httpx.InvalidRequest("note: too long, max %d characters", maxNote)
	}
	return nil
}

// Features returns every switch by feature ID.
func (s *Store) Features(ctx context.Context) (map[string]Switch, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, enabled, min_version_code, max_version_code, note FROM features`)
	if err != nil {
		return nil, fmt.Errorf("list features: %w", err)
	}
	defer rows.Close()
	out := make(map[string]Switch)
	for rows.Next() {
		var (
			id string
			f  Switch
		)
		if err := rows.Scan(&id, &f.Enabled, &f.MinVersionCode, &f.MaxVersionCode, &f.Note); err != nil {
			return nil, fmt.Errorf("scan feature: %w", err)
		}
		out[id] = f
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list features: %w", err)
	}
	return out, nil
}

// SetFeature validates and saves a switch.
func (s *Store) SetFeature(ctx context.Context, id string, f Switch) error {
	if err := f.validate(id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT OR REPLACE INTO features (id, enabled, min_version_code, max_version_code, note)
		VALUES (?, ?, ?, ?, ?)`, id, f.Enabled, f.MinVersionCode, f.MaxVersionCode, f.Note)
	if err != nil {
		return fmt.Errorf("set feature: %w", err)
	}
	return nil
}

// ResetFeature removes a switch, which turns the feature on for everyone.
func (s *Store) ResetFeature(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM features WHERE id = ?`, id); err != nil {
		return fmt.Errorf("reset feature: %w", err)
	}
	return nil
}

package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

// Version is a Mauve release. Only the code is ever compared.
type Version struct {
	Code int64  `json:"version_code"`
	Name string `json:"version_name"`
}

// ClientVersions tells clients when to update. A nil threshold is off.
type ClientVersions struct {
	Recommended *Version `json:"recommended,omitempty"`
	Minimum     *Version `json:"minimum,omitempty"`
	ReleaseURL  string   `json:"release_url"`
}

var defaultVersions = ClientVersions{ReleaseURL: "https://github.com/x-mauve/mauve4A/releases/latest"}

func (v ClientVersions) validate() error {
	for field, version := range map[string]*Version{"recommended": v.Recommended, "minimum": v.Minimum} {
		if version == nil {
			continue
		}
		if version.Code <= 0 {
			return httpx.InvalidRequest("%s.version_code: must be positive", field)
		}
		if version.Name == "" {
			return httpx.InvalidRequest("%s.version_name: required", field)
		}
	}
	if v.Recommended != nil && v.Minimum != nil && v.Minimum.Code > v.Recommended.Code {
		return httpx.InvalidRequest("minimum: above recommended")
	}
	if u, err := url.Parse(v.ReleaseURL); err != nil || u.Scheme != "https" || u.Host == "" {
		return httpx.InvalidRequest("release_url: must be an https URL")
	}
	return nil
}

// ClientVersions returns the saved versions, or no thresholds by default.
func (s *Store) ClientVersions(ctx context.Context) (ClientVersions, error) {
	var raw []byte
	err := s.db.QueryRowContext(ctx, `SELECT value FROM client_versions`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultVersions, nil
	}
	if err != nil {
		return ClientVersions{}, fmt.Errorf("get client versions: %w", err)
	}
	var v ClientVersions
	if err := json.Unmarshal(raw, &v); err != nil {
		return ClientVersions{}, fmt.Errorf("decode client versions: %w", err)
	}
	return v, nil
}

// SetClientVersions validates and saves v as a whole.
func (s *Store) SetClientVersions(ctx context.Context, v ClientVersions) error {
	if err := v.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode client versions: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR REPLACE INTO client_versions (id, value) VALUES (1, ?)`, raw); err != nil {
		return fmt.Errorf("set client versions: %w", err)
	}
	return nil
}

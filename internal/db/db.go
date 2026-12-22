// Package db opens the SQLite database and migrates each module's tables.
package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// Open opens (or creates) the database at path. Use ":memory:" for an
// ephemeral database.
func Open(ctx context.Context, path string) (*sql.DB, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=secure_delete(1)"
	d, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite allows a single writer; one connection avoids SQLITE_BUSY
	// and keeps ":memory:" databases shared across calls.
	d.SetMaxOpenConns(1)
	if err := InTx(ctx, d, prepareVersions); err != nil {
		d.Close()
		return nil, fmt.Errorf("prepare schema versions: %w", err)
	}
	return d, nil
}

// InTx runs fn in a transaction and commits it if fn succeeds. There is one
// connection, so fn must use tx only: a query on the database would deadlock.
func InTx(ctx context.Context, d *sql.DB, fn func(ctx context.Context, tx *sql.Tx) error) error {
	tx, err := d.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(ctx, tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// FlushDeleted drops deleted rows from the write-ahead log. secure_delete
// zeroes them in the main file, but the log keeps old pages until a
// checkpoint.
func FlushDeleted(ctx context.Context, d *sql.DB) error {
	var busy, logged, moved int
	err := d.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logged, &moved)
	if err != nil {
		return fmt.Errorf("checkpoint: %w", err)
	}
	if busy != 0 {
		return errors.New("checkpoint: the database is in use by another process")
	}
	return nil
}

// prepareVersions creates the table of per-module schema versions. An
// extraBadges database counted all migrations in PRAGMA user_version: the
// first two built the badges table and the third the clients table.
func prepareVersions(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_versions (
		module  TEXT    PRIMARY KEY,
		version INTEGER NOT NULL
	)`)
	if err != nil {
		return err
	}
	var legacy int
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&legacy); err != nil {
		return err
	}
	if legacy == 0 {
		return nil
	}
	if err := setVersion(ctx, tx, "badges", min(legacy, 2)); err != nil {
		return err
	}
	if err := setVersion(ctx, tx, "clients", max(legacy-2, 0)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `PRAGMA user_version = 0`)
	return err
}

// Migrate brings module's tables up to date. migrations[i] upgrades them from
// version i to i+1, so a list is append only once it has shipped.
func Migrate(ctx context.Context, d *sql.DB, module string, migrations []string) error {
	var version int
	err := d.QueryRowContext(ctx, `SELECT version FROM schema_versions WHERE module = ?`, module).Scan(&version)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read %s schema version: %w", module, err)
	}
	if version > len(migrations) {
		return fmt.Errorf("%s schema is at version %d, this server knows only %d", module, version, len(migrations))
	}
	for i := version; i < len(migrations); i++ {
		err := InTx(ctx, d, func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
				return err
			}
			return setVersion(ctx, tx, module, i+1)
		})
		if err != nil {
			return fmt.Errorf("%s migration %d: %w", module, i+1, err)
		}
	}
	return nil
}

func setVersion(ctx context.Context, tx *sql.Tx, module string, version int) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO schema_versions (module, version) VALUES (?, ?)
		ON CONFLICT(module) DO UPDATE SET version = excluded.version`, module, version)
	return err
}

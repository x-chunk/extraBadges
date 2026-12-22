package db_test

import (
	"context"
	"path/filepath"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/db"
)

func TestMigrate(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	first := []string{`CREATE TABLE a (x INTEGER)`}
	second := append(first, `ALTER TABLE a ADD COLUMN y INTEGER`)

	for _, migrations := range [][]string{first, first, second, second} {
		d, err := db.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Migrate(ctx, d, "a", migrations); err != nil {
			t.Fatal(err)
		}
		// Another module's versions are its own.
		if err := db.Migrate(ctx, d, "b", []string{`CREATE TABLE IF NOT EXISTS b (x INTEGER)`}); err != nil {
			t.Fatal(err)
		}
		d.Close()
	}

	d, err := db.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.ExecContext(ctx, `INSERT INTO a (x, y) VALUES (1, 2)`); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, d, "a", first); err == nil {
		t.Fatal("an older server accepted a newer schema")
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if err := db.Migrate(ctx, d, "a", []string{`CREATE TABLE a (x INTEGER); SELECT nope`}); err == nil {
		t.Fatal("expected an error")
	}
	if err := db.Migrate(ctx, d, "a", []string{`CREATE TABLE a (x INTEGER)`}); err != nil {
		t.Fatalf("after a rollback: %v", err)
	}
}

func TestOpenBadPath(t *testing.T) {
	if _, err := db.Open(context.Background(), filepath.Join(t.TempDir(), "missing", "x.db")); err == nil {
		t.Fatal("expected error for unwritable path")
	}
}

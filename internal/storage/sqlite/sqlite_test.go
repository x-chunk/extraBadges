package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/badge"
	"go.mauve.xchunk.org/orbit/internal/client"
	"go.mauve.xchunk.org/orbit/internal/storage/storagetest"
)

func open(t *testing.T, path string) *Repository {
	t.Helper()
	r, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestContract(t *testing.T) {
	storagetest.Run(t, func(t *testing.T) badge.Repository {
		return open(t, filepath.Join(t.TempDir(), "test.db"))
	})
}

func TestPersistsAcrossReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")
	r, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	want := badge.Badge{UserID: 1, EmojiID: 2, Description: "x"}
	if err := r.Create(ctx, want); err != nil {
		t.Fatal(err)
	}
	r.Close()

	got, err := open(t, path).Get(ctx, 1)
	if err != nil || got != want {
		t.Fatalf("after reopen: %+v, %v", got, err)
	}
}

func TestConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	r := open(t, filepath.Join(t.TempDir(), "test.db"))
	var wg sync.WaitGroup
	for i := range int64(50) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := r.Upsert(ctx, badge.Badge{UserID: i + 1, EmojiID: 1, Description: "a"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if list, _ := r.List(ctx); len(list) != 50 {
		t.Fatalf("got %d rows", len(list))
	}
}

func TestClosedDBErrors(t *testing.T) {
	ctx := context.Background()
	r, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	b := badge.Badge{UserID: 1, EmojiID: 1, Description: "a"}
	checks := map[string]error{
		"get":    func() error { _, err := r.Get(ctx, 1); return err }(),
		"list":   func() error { _, err := r.List(ctx); return err }(),
		"many":   func() error { _, err := r.GetMany(ctx, []int64{1}); return err }(),
		"create": r.Create(ctx, b),
		"upsert": r.Upsert(ctx, b),
		"update": r.Update(ctx, b),
		"delete": r.Delete(ctx, 1),
	}
	for name, err := range checks {
		if err == nil {
			t.Errorf("%s on closed db: expected error", name)
		}
	}
}

// An extraBadges database tracks its schema in PRAGMA user_version.
func TestAdoptsLegacyDatabase(t *testing.T) {
	ctx := context.Background()
	const (
		badgesV1 = `CREATE TABLE badges (user_id INTEGER PRIMARY KEY, emoji_id INTEGER NOT NULL, title TEXT NOT NULL,
			created_at TEXT NOT NULL DEFAULT '', updated_at TEXT NOT NULL DEFAULT '');
			INSERT INTO badges (user_id, emoji_id, title) VALUES (1, 2, 'old');`
		badgesV2 = `ALTER TABLE badges RENAME COLUMN title TO description;`
		clients  = `CREATE TABLE clients (user_id INTEGER PRIMARY KEY, last_seen TEXT NOT NULL, hidden INTEGER NOT NULL DEFAULT 0);
			INSERT INTO clients (user_id, last_seen) VALUES (1, '2026-01-02T03:04:05Z');`
	)
	for version, schema := range []string{
		1: badgesV1,
		2: badgesV1 + badgesV2,
		3: badgesV1 + badgesV2 + clients,
	} {
		if version == 0 {
			continue
		}
		t.Run(fmt.Sprint("version ", version), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "legacy.db")
			raw, err := sql.Open("sqlite", "file:"+path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := raw.ExecContext(ctx, schema+fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
				t.Fatal(err)
			}
			raw.Close()

			open(t, path).Close()
			r := open(t, path) // the second start must not see a legacy database again
			got, err := r.Get(ctx, 1)
			if err != nil || got != (badge.Badge{UserID: 1, EmojiID: 2, Description: "old"}) {
				t.Fatalf("badge = %+v, %v", got, err)
			}
			marks, err := r.Clients().GetMany(ctx, []int64{1})
			if err != nil || (len(marks) == 1) != (version == 3) {
				t.Fatalf("clients = %+v, %v", marks, err)
			}
		})
	}
}

func TestMigrationsAreIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	open(t, path).Close()
	open(t, path)
}

func TestClientsContract(t *testing.T) {
	storagetest.RunClients(t, func(t *testing.T) client.Repository {
		return open(t, filepath.Join(t.TempDir(), "test.db")).Clients()
	})
}

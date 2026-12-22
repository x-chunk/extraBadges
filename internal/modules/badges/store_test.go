package badges

import (
	"context"
	"errors"
	"sync"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/db"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	d, err := db.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := db.Migrate(context.Background(), d, "badges", migrations); err != nil {
		t.Fatal(err)
	}
	return &Store{db: d}
}

func newBadge(userID, emojiID int64, description string) Badge {
	return Badge{UserID: userID, look: look{EmojiID: emojiID, Description: description}}
}

func TestStore(t *testing.T) {
	ctx := context.Background()

	t.Run("get missing", func(t *testing.T) {
		if _, err := newStore(t).Get(ctx, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("want ErrNotFound, got %v", err)
		}
	})

	t.Run("create and get keeps int64 precision", func(t *testing.T) {
		r := newStore(t)
		want := newBadge(1256738876, 5276360730361229322, "t")
		if err := r.Create(ctx, want); err != nil {
			t.Fatal(err)
		}
		got, err := r.Get(ctx, want.UserID)
		if err != nil || got != want {
			t.Fatalf("Get = %+v, %v; want %+v", got, err, want)
		}
	})

	t.Run("create duplicate", func(t *testing.T) {
		r := newStore(t)
		b := newBadge(1, 1, "a")
		if err := r.Create(ctx, b); err != nil {
			t.Fatal(err)
		}
		b.EmojiID = 2
		if err := r.Create(ctx, b); !errors.Is(err, ErrAlreadyExists) {
			t.Fatalf("want ErrAlreadyExists, got %v", err)
		}
		if got, _ := r.Get(ctx, 1); got.EmojiID != 1 {
			t.Fatalf("duplicate create overwrote data: %+v", got)
		}
	})

	t.Run("upsert inserts and replaces", func(t *testing.T) {
		r := newStore(t)
		for _, emoji := range []int64{1, 2} {
			if err := r.Upsert(ctx, newBadge(1, emoji, "a")); err != nil {
				t.Fatal(err)
			}
			if got, _ := r.Get(ctx, 1); got.EmojiID != emoji {
				t.Fatalf("after upsert emoji=%d got %+v", emoji, got)
			}
		}
	})

	t.Run("update", func(t *testing.T) {
		r := newStore(t)
		if err := r.Update(ctx, newBadge(1, 1, "a")); !errors.Is(err, ErrNotFound) {
			t.Fatalf("update missing: want ErrNotFound, got %v", err)
		}
		_ = r.Create(ctx, newBadge(1, 1, "a"))
		if err := r.Update(ctx, newBadge(1, 5, "b")); err != nil {
			t.Fatal(err)
		}
		if got, _ := r.Get(ctx, 1); got != newBadge(1, 5, "b") {
			t.Fatalf("stale after update: %+v", got)
		}
	})

	t.Run("delete", func(t *testing.T) {
		r := newStore(t)
		_ = r.Create(ctx, newBadge(1, 1, "a"))
		if err := r.Delete(ctx, 1); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Get(ctx, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("stale after delete: %v", err)
		}
		if err := r.Delete(ctx, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("second delete: want ErrNotFound, got %v", err)
		}
	})

	t.Run("list sorted, empty is non-nil", func(t *testing.T) {
		r := newStore(t)
		list, err := r.List(ctx)
		if err != nil || list == nil || len(list) != 0 {
			t.Fatalf("empty list = %#v, %v", list, err)
		}
		for _, id := range []int64{3, 1, 2} {
			_ = r.Create(ctx, newBadge(id, id, "a"))
		}
		list, _ = r.List(ctx)
		if len(list) != 3 || list[0].UserID != 1 || list[1].UserID != 2 || list[2].UserID != 3 {
			t.Fatalf("list = %+v", list)
		}
	})

	t.Run("get many", func(t *testing.T) {
		r := newStore(t)
		if got, err := r.GetMany(ctx, nil); err != nil || len(got) != 0 {
			t.Fatalf("empty GetMany = %+v, %v", got, err)
		}
		for _, id := range []int64{1, 2} {
			_ = r.Create(ctx, newBadge(id, id*10, "a"))
		}
		got, err := r.GetMany(ctx, []int64{1, 2, 3})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 || got[1].EmojiID != 10 || got[2].EmojiID != 20 {
			t.Fatalf("GetMany = %+v", got)
		}
		if _, ok := got[3]; ok {
			t.Fatal("missing id present in result")
		}
	})
}

func TestConcurrentWrites(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	var wg sync.WaitGroup
	for i := range int64(50) {
		wg.Go(func() {
			if err := s.Upsert(ctx, newBadge(i+1, 1, "a")); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if list, _ := s.List(ctx); len(list) != 50 {
		t.Fatalf("got %d rows", len(list))
	}
}

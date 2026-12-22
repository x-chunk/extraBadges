package badge_test

import (
	"context"
	"errors"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/badge"
	"go.mauve.xchunk.org/orbit/internal/storage/sqlite"
)

func newRepo(t *testing.T, badges ...badge.Badge) badge.Repository {
	t.Helper()
	db, err := sqlite.Open(context.Background(), ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, b := range badges {
		if err := db.Create(context.Background(), b); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name        string
		in          badge.Badge
		wantErr     bool
		description string
	}{
		{"ok", badge.Badge{UserID: 1, EmojiID: 2, Description: " hi "}, false, "hi"},
		{"empty description", badge.Badge{UserID: 1, EmojiID: 2, Description: "  "}, false, ""},
		{"zero user", badge.Badge{EmojiID: 2}, true, ""},
		{"negative emoji", badge.Badge{UserID: 1, EmojiID: -1}, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := tt.in
			err := b.Validate()
			if tt.wantErr {
				if !errors.Is(err, badge.ErrInvalid) {
					t.Fatalf("want ErrInvalid, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if b.Description != tt.description {
				t.Errorf("description = %q, want %q", b.Description, tt.description)
			}
		})
	}
}

func TestService(t *testing.T) {
	ctx := context.Background()
	svc := badge.NewService(newRepo(t))

	if _, err := svc.Get(ctx, 0); !errors.Is(err, badge.ErrInvalid) {
		t.Fatalf("Get(0): want ErrInvalid, got %v", err)
	}
	if _, err := svc.Create(ctx, badge.Badge{UserID: 1}); !errors.Is(err, badge.ErrInvalid) {
		t.Fatalf("Create invalid: want ErrInvalid, got %v", err)
	}
	created, err := svc.Create(ctx, badge.Badge{UserID: 1, EmojiID: 10})
	if err != nil {
		t.Fatal(err)
	}
	if created.Description != "" {
		t.Errorf("unexpected description: %q", created.Description)
	}
	if _, err := svc.Create(ctx, badge.Badge{UserID: 1, EmojiID: 11}); !errors.Is(err, badge.ErrAlreadyExists) {
		t.Fatalf("duplicate: want ErrAlreadyExists, got %v", err)
	}
	if _, err := svc.Put(ctx, badge.Badge{UserID: 1, EmojiID: 12, Description: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Put(ctx, badge.Badge{UserID: 1}); !errors.Is(err, badge.ErrInvalid) {
		t.Fatalf("Put invalid: want ErrInvalid, got %v", err)
	}
	got, err := svc.Get(ctx, 1)
	if err != nil || got.EmojiID != 12 || got.Description != "x" {
		t.Fatalf("Get after Put = %+v, %v", got, err)
	}
	list, err := svc.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("List = %v, %v", list, err)
	}
	if err := svc.Delete(ctx, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(ctx, 1); !errors.Is(err, badge.ErrNotFound) {
		t.Fatalf("after delete: want ErrNotFound, got %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestServiceUpdate(t *testing.T) {
	ctx := context.Background()
	svc := badge.NewService(newRepo(t, badge.Badge{UserID: 1, EmojiID: 10, Description: "old"}))

	if _, err := svc.Update(ctx, 2, badge.Patch{EmojiID: ptr[int64](1)}); !errors.Is(err, badge.ErrNotFound) {
		t.Fatalf("missing: want ErrNotFound, got %v", err)
	}
	got, err := svc.Update(ctx, 1, badge.Patch{Description: ptr("new")})
	if err != nil || got != (badge.Badge{UserID: 1, EmojiID: 10, Description: "new"}) {
		t.Fatalf("description patch = %+v, %v", got, err)
	}
	got, err = svc.Update(ctx, 1, badge.Patch{EmojiID: ptr[int64](20)})
	if err != nil || got.EmojiID != 20 || got.Description != "new" {
		t.Fatalf("emoji patch = %+v, %v", got, err)
	}
	if _, err := svc.Update(ctx, 1, badge.Patch{EmojiID: ptr[int64](-1)}); !errors.Is(err, badge.ErrInvalid) {
		t.Fatalf("invalid: want ErrInvalid, got %v", err)
	}
	if got, _ := svc.Get(ctx, 1); got.EmojiID != 20 {
		t.Fatalf("invalid patch was persisted: %+v", got)
	}
}

package sqlite

import (
	"context"
	"testing"

	"go.mauve.xchunk.org/orbit/internal/client"
	"go.mauve.xchunk.org/orbit/internal/db"
	"go.mauve.xchunk.org/orbit/internal/storage/storagetest"
)

func TestClientsContract(t *testing.T) {
	storagetest.RunClients(t, func(t *testing.T) client.Repository {
		d, err := db.Open(context.Background(), ":memory:")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		c, err := NewClients(context.Background(), d)
		if err != nil {
			t.Fatal(err)
		}
		return c
	})
}

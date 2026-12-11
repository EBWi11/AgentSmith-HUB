package rules_engine

import (
	"os"
	"sync"
	"testing"

	"github.com/cockroachdb/pebble"
)

// Every hot reload or restart builds a fresh per-instance store. Without
// removing the directory on close, each cycle leaves one behind forever.
func TestPebbleCEPValueStoreRemovesDirectoryOnClose(t *testing.T) {
	store, err := NewPebbleCEPValueStore("cleanup_probe")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	dbPath := store.dbPath
	if dbPath == "" {
		t.Fatal("store did not record its directory")
	}
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("store directory missing before close: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}

	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("store directory still present after close: %v", err)
	}
}

func TestPebbleCEPValueStoreCloseIsIdempotent(t *testing.T) {
	store, err := NewPebbleCEPValueStore("cleanup_idempotent_probe")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("first close failed: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("second close must be a no-op, got: %v", err)
	}
}

func TestPebbleCEPValueStoreDeletedSnapshotCannotBeCommitted(t *testing.T) {
	db, err := pebble.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := &PebbleCEPValueStore{
		db: db, writeQueue: make(chan *pebblePutRequest, 1), stopCh: make(chan struct{}),
	}
	t.Cleanup(func() { _ = store.Close() })

	ref, err := store.PutSnapshot(map[string]interface{}{"key": "value"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	queued := <-store.writeQueue
	if err := store.DeleteSnapshot(ref); err != nil {
		t.Fatal(err)
	}
	if err := store.commitPutBatch([]*pebblePutRequest{queued}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.GetSnapshot(ref); err == nil {
		t.Fatal("a queued write recreated a deleted snapshot")
	}
}

func TestPebbleCEPValueStoreConcurrentClose(t *testing.T) {
	store, err := NewPebbleCEPValueStore("cleanup-concurrent")
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.PutSnapshot(map[string]interface{}{"key": "value"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() { _, _ = store.GetSnapshot(ref) })
	wg.Go(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if _, err := store.GetSnapshot(ref); err == nil {
		t.Fatal("closed store still read a snapshot")
	}
}

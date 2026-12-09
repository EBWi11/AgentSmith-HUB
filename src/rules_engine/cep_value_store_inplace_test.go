package rules_engine

// GetSnapshot used to copy the pebble value into a fresh slice before decoding.
// It now decodes in place and releases the closer afterwards, which is only safe
// if the decoded bytes are consumed before Close. These tests pin that.

import (
	"strings"
	"testing"
	"time"
)

func TestGetSnapshotDecodesBeforeReleasingCloser(t *testing.T) {
	store, err := NewPebbleCEPValueStore("test-get-inplace")
	if err != nil {
		t.Fatalf("NewPebbleCEPValueStore failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	// Large enough that the value is served from a pebble block rather than an
	// inline value.
	want := strings.Repeat("abcdefgh", 512)
	ref, err := store.PutSnapshot(map[string]interface{}{"cmd": want, "n": 7}, 0)
	if err != nil {
		t.Fatalf("PutSnapshot failed: %v", err)
	}

	// Wait until the async writer has moved the value out of the inflight map so
	// the read really goes through pebble.
	deadline := time.Now().Add(3 * time.Second)
	for {
		data, err := store.GetSnapshot(ref)
		if err == nil && data["cmd"] == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("snapshot never became readable: %v", err)
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Repeated reads must stay stable: an in-place decode must not depend on the
	// pebble value outliving the closer.
	for i := 0; i < 200; i++ {
		data, err := store.GetSnapshot(ref)
		if err != nil {
			t.Fatalf("read %d: %v", i, err)
		}
		if data["cmd"] != want {
			t.Fatalf("read %d: payload corrupted", i)
		}
	}

	if _, err := store.GetSnapshot("missing-ref"); err == nil {
		t.Fatal("expected an error for a missing ref")
	}
}

// Deleting the snapshot must not be affected by the closer handling either.
func TestGetSnapshotAfterDelete(t *testing.T) {
	store, err := NewPebbleCEPValueStore("test-get-inplace-delete")
	if err != nil {
		t.Fatalf("NewPebbleCEPValueStore failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	ref, err := store.PutSnapshot(map[string]interface{}{"k": "v"}, 0)
	if err != nil {
		t.Fatalf("PutSnapshot failed: %v", err)
	}
	if err := store.DeleteSnapshot(ref); err != nil {
		t.Fatalf("DeleteSnapshot failed: %v", err)
	}
	if _, err := store.GetSnapshot(ref); err == nil {
		t.Fatal("expected an error after the snapshot was deleted")
	}
}

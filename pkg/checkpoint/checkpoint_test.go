package checkpoint

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSnapListRestore(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "cp"))

	target := filepath.Join(dir, "note.md")
	if err := os.WriteFile(target, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	entry, err := store.Snap(target, []byte("v1"), "write_file")
	if err != nil {
		t.Fatalf("Snap: %v", err)
	}
	if entry.Path != target || entry.Size != 2 || entry.Tool != "write_file" {
		t.Fatalf("unexpected entry: %+v", entry)
	}

	entries, err := store.List(10)
	if err != nil || len(entries) != 1 {
		t.Fatalf("List: %v %v", entries, err)
	}

	// file changed after the snapshot: restore must refuse without force
	if err := os.WriteFile(target, []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(entry.ID[:8], "", false); err == nil {
		t.Fatal("expected refusal for changed file")
	}
	if _, err := store.Restore(entry.ID, "", true); err != nil {
		t.Fatalf("Restore force: %v", err)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, []byte("v1")) {
		t.Fatalf("content = %q, want v1", got)
	}
}

func TestSnapTooLarge(t *testing.T) {
	store := NewStore(t.TempDir())
	big := make([]byte, MaxSnapshotSize+1)
	if _, err := store.Snap("x", big, "write_file"); err != ErrTooLarge {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
}

func TestRestoreRejectsSecretPath(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "cp"))
	target := filepath.Join(dir, "a.md")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	e, err := store.Snap(target, []byte("x"), "write_file")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Restore(e.ID, filepath.Join(dir, ".env"), true); err == nil {
		t.Fatal("expected refusal for .env target")
	}
}

func TestPruneByAgeAndCount(t *testing.T) {
	dir := t.TempDir()
	store := NewStore(filepath.Join(dir, "cp"))

	// three snapshots, the oldest one dated beyond maxAge
	var ids []string
	for i := 0; i < 3; i++ {
		e, err := store.Snap(filepath.Join(dir, "f"), []byte("x"), "edit_file")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, e.ID)
		time.Sleep(2 * time.Millisecond)
	}
	old, err := store.Get(ids[0])
	if err != nil {
		t.Fatal(err)
	}
	old.CreatedAt = time.Now().Add(-30 * 24 * time.Hour)
	raw, _ := json.MarshalIndent(old, "", "  ")
	if err := os.WriteFile(store.metaPath(old.ID), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	store.WithLimits(2, DefaultMaxAge)
	removed, err := store.Prune()
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	if _, err := os.Stat(store.blobPath(old.ID)); !os.IsNotExist(err) {
		t.Fatalf("old blob still exists: %v", err)
	}
}

func TestGetAmbiguousPrefix(t *testing.T) {
	store := NewStore(t.TempDir())
	a, _ := store.Snap("a", []byte("1"), "write_file")
	b, _ := store.Snap("b", []byte("2"), "write_file")
	prefix := ""
	for i := 1; i <= len(a.ID) && i <= len(b.ID); i++ {
		if a.ID[:i] == b.ID[:i] {
			prefix = a.ID[:i]
		} else {
			break
		}
	}
	if prefix == "" {
		t.Skip("ids share no prefix")
	}
	if _, err := store.Get(prefix); err == nil {
		t.Fatalf("expected ambiguous error for prefix %q", prefix)
	}
}

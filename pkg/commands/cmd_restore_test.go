package commands

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/checkpoint"
)

func newRestoreFixture(t *testing.T) (*checkpoint.Store, string) {
	t.Helper()
	dir := t.TempDir()
	target := filepath.Join(dir, "note.md")
	if err := os.WriteFile(target, []byte("good\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := checkpoint.NewStore(filepath.Join(dir, "cp"))
	if _, err := store.Snap(target, []byte("good\n"), "edit_file"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return store, target
}

func runRestore(t *testing.T, rt *Runtime, text string) string {
	t.Helper()
	var reply string
	req := Request{
		Text: text,
		Reply: func(s string) error {
			reply = s
			return nil
		},
	}
	if err := handleRestore(context.Background(), req, rt); err != nil {
		t.Fatalf("handleRestore(%q) error: %v", text, err)
	}
	return reply
}

func TestRestoreCommand_ListWithoutArgs(t *testing.T) {
	store, _ := newRestoreFixture(t)
	out := runRestore(t, &Runtime{Checkpoints: store}, "/restore")
	if !strings.Contains(out, "Recent checkpoints") || !strings.Contains(out, "note.md") {
		t.Fatalf("list output=%q", out)
	}
}

func TestRestoreCommand_RollsBackFile(t *testing.T) {
	store, target := newRestoreFixture(t)
	entries, err := store.List(1)
	if err != nil || len(entries) != 1 {
		t.Fatalf("list: %v, %d", err, len(entries))
	}
	out := runRestore(t, &Runtime{Checkpoints: store}, "/restore "+shortID(entries[0].ID))
	if !strings.Contains(out, "Restored") {
		t.Fatalf("restore output=%q", out)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "good\n" {
		t.Fatalf("content=%q, want %q", got, "good\n")
	}
}

func TestRestoreCommand_KeepsReplacedVersion(t *testing.T) {
	store, target := newRestoreFixture(t)
	entries, _ := store.List(1)
	rt := &Runtime{Checkpoints: store}

	out := runRestore(t, rt, "/restore "+shortID(entries[0].ID))
	if !strings.Contains(out, "Restored") || !strings.Contains(out, "undo with /restore") {
		t.Fatalf("restore output=%q", out)
	}
	if got, _ := os.ReadFile(target); string(got) != "good\n" {
		t.Fatalf("content=%q, want %q", got, "good\n")
	}

	// The replaced "bad" version must be reachable for one-step undo.
	undo := out[strings.LastIndex(out, "/restore ")+len("/restore "):]
	undo = strings.TrimSuffix(strings.TrimSpace(undo), ".")
	out = runRestore(t, rt, "/restore "+undo)
	if !strings.Contains(out, "Restored") {
		t.Fatalf("undo output=%q", out)
	}
	if got, _ := os.ReadFile(target); string(got) != "bad\n" {
		t.Fatalf("after undo content=%q, want %q", got, "bad\n")
	}
}

func TestRestoreCommand_Disabled(t *testing.T) {
	out := runRestore(t, &Runtime{}, "/restore")
	if !strings.Contains(out, "disabled") {
		t.Fatalf("output=%q", out)
	}
}

func TestRestoreCommand_Registered(t *testing.T) {
	reg := NewRegistry(BuiltinDefinitions())
	if _, ok := reg.Lookup("restore"); !ok {
		t.Fatal("restore command is not registered")
	}
}

func TestHumanSizeAndShortID(t *testing.T) {
	if humanSize(512) != "512B" || humanSize(2048) != "2.0K" || humanSize(3<<20) != "3.0M" {
		t.Fatalf("humanSize mismatch: %s %s %s", humanSize(512), humanSize(2048), humanSize(3<<20))
	}
	id := time.Now().Format("20060102-150405.000") + "-deadbeef"
	if shortID(id) != "deadbeef" {
		t.Fatalf("shortID(%q)=%q", id, shortID(id))
	}
}

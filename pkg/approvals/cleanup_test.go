package approvals

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeRawFile(t *testing.T, path string, entries []Entry) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	data, err := json.MarshalIndent(fileData{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func readRawFile(t *testing.T, path string) []Entry {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var fd fileData
	if err := json.Unmarshal(data, &fd); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return fd.Entries
}

func rawEntry(id string, state State, created, expires time.Time) Entry {
	return Entry{
		ID:      id,
		Command: "cmd-" + id,
		Class:   "fs-delete",
		State:   state,
		Created: created,
		Expires: expires,
	}
}

// The point of the janitor: finished and long-expired entries must disappear
// from the file, not just from the in-memory view.
func TestCleanExpiredDropsFinishedAndLongExpired(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	now := time.Now()
	writeRawFile(t, path, []Entry{
		rawEntry("used1", StateUsed, now.Add(-time.Hour), now.Add(-30*time.Minute)),
		rawEntry("denied1", StateDenied, now.Add(-2*time.Hour), now.Add(-time.Hour)),
		rawEntry("stale1", StatePending, now.Add(-72*time.Hour), now.Add(-48*time.Hour)),
		rawEntry("live1", StatePending, now, now.Add(10*time.Minute)),
	})

	s := New(path)
	removed, err := s.CleanExpired()
	if err != nil {
		t.Fatalf("CleanExpired: %v", err)
	}
	if removed != 3 {
		t.Fatalf("want 3 removed, got %d", removed)
	}
	left := readRawFile(t, path)
	if len(left) != 1 || left[0].ID != "live1" {
		t.Fatalf("unexpected entries left: %+v", left)
	}
}

// A request that expired recently stays for the grace window, so the audit log
// and the file do not disagree about what happened.
func TestCleanExpiredKeepsGraceWindow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	now := time.Now()
	writeRawFile(t, path, []Entry{
		rawEntry("recent", StatePending, now.Add(-2*time.Hour), now.Add(-time.Hour)),
	})

	s := New(path)
	removed, err := s.CleanExpired()
	if err != nil {
		t.Fatalf("CleanExpired: %v", err)
	}
	if removed != 0 {
		t.Fatalf("entry inside grace window must stay, removed %d", removed)
	}
	if left := readRawFile(t, path); len(left) != 1 {
		t.Fatalf("grace-window entry was dropped: %+v", left)
	}
}

func TestCleanExpiredOnMissingFile(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "approvals.json"))
	removed, err := s.CleanExpired()
	if err != nil {
		t.Fatalf("CleanExpired: %v", err)
	}
	if removed != 0 {
		t.Fatalf("want 0 removed, got %d", removed)
	}
	if _, err := os.Stat(s.path); !os.IsNotExist(err) {
		t.Fatalf("cleanup must not create a store file, stat err = %v", err)
	}
}

func TestCleanExpiredIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	now := time.Now()
	writeRawFile(t, path, []Entry{
		rawEntry("used1", StateUsed, now.Add(-time.Hour), now.Add(-time.Minute)),
		rawEntry("live1", StatePending, now, now.Add(10*time.Minute)),
	})
	s := New(path)
	if _, err := s.CleanExpired(); err != nil {
		t.Fatalf("first CleanExpired: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	removed, err := s.CleanExpired()
	if err != nil {
		t.Fatalf("second CleanExpired: %v", err)
	}
	if removed != 0 {
		t.Fatalf("second pass must remove nothing, got %d", removed)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatal("clean file must not be rewritten")
	}
}

// Regression for the original bug: a normal operation used to leave garbage on
// disk because the filtered list was never written back.
func TestAnyMutationPersistsCleanup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	now := time.Now()
	writeRawFile(t, path, []Entry{
		rawEntry("used1", StateUsed, now.Add(-time.Hour), now.Add(-time.Minute)),
		rawEntry("stale1", StatePending, now.Add(-72*time.Hour), now.Add(-48*time.Hour)),
	})

	s := New(path)
	if _, err := s.Request("echo hi", "shell", time.Minute); err != nil {
		t.Fatalf("Request: %v", err)
	}
	left := readRawFile(t, path)
	if len(left) != 1 || left[0].Command != "echo hi" {
		t.Fatalf("mutation must persist cleanup, file has: %+v", left)
	}
}

func TestJanitorPrunesInBackground(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	now := time.Now()
	writeRawFile(t, path, []Entry{
		rawEntry("stale1", StatePending, now.Add(-72*time.Hour), now.Add(-48*time.Hour)),
		rawEntry("used1", StateUsed, now.Add(-time.Hour), now.Add(-time.Minute)),
	})

	s := New(path)
	s.Start(5 * time.Millisecond)
	t.Cleanup(s.Stop)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(readRawFile(t, path)) == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("janitor did not prune the file: %+v", readRawFile(t, path))
}

func TestJanitorStartStopIdempotent(t *testing.T) {
	s := New(filepath.Join(t.TempDir(), "approvals.json"))
	s.Start(0) // zero interval falls back to the default, must not panic
	s.Start(time.Hour)
	s.Stop()
	s.Stop()
	if _, err := s.CleanExpired(); err != nil {
		t.Fatalf("store must stay usable after Stop: %v", err)
	}
}

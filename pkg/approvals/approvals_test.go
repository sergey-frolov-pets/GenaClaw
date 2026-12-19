package approvals

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *Store {
	t.Helper()
	return New(filepath.Join(t.TempDir(), "approvals.json"))
}

func TestRequestIsStableID(t *testing.T) {
	s := newTestStore(t)
	id1, err := s.Request("rm -rf tmp/x", "fs-delete", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	id2, err := s.Request("rm -rf tmp/x", "fs-delete", time.Minute)
	if err != nil {
		t.Fatalf("Request repeat: %v", err)
	}
	if id1 != id2 {
		t.Fatalf("same command must map to same id: %q vs %q", id1, id2)
	}
	if id1 != ID("rm -rf tmp/x") {
		t.Fatalf("unexpected id %q", id1)
	}
	if got := s.Consume("rm -rf tmp/x"); got {
		t.Fatal("pending request must not be consumable")
	}
}

func TestApproveAllowsExactlyOnce(t *testing.T) {
	s := newTestStore(t)
	id, err := s.Request("pkill -f worker", "process-kill", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	entry, err := s.Approve(id)
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if entry.State != StateApproved || entry.Class != "process-kill" {
		t.Fatalf("unexpected entry: %+v", entry)
	}
	if !s.Consume("pkill -f worker") {
		t.Fatal("approved command must be consumable")
	}
	if s.Consume("pkill -f worker") {
		t.Fatal("approval must be one-shot")
	}
	if _, err := s.Approve(id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("used approval must be gone, got %v", err)
	}
}

func TestApproveUnknownID(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Approve("deadbeef"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestDenyBlocksCommand(t *testing.T) {
	s := newTestStore(t)
	id, err := s.Request("git push --force origin main", "git-destructive", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if _, err := s.Deny(id); err != nil {
		t.Fatalf("Deny: %v", err)
	}
	if s.Consume("git push --force origin main") {
		t.Fatal("denied command must not be consumable")
	}
}

func TestExpiredApprovalIsNotConsumed(t *testing.T) {
	s := newTestStore(t)
	now := time.Now()
	s.now = func() time.Time { return now }

	id, err := s.Request("killall node", "process-kill", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if _, err := s.Approve(id); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	now = now.Add(DefaultTTL + time.Second)
	if s.Consume("killall node") {
		t.Fatal("expired approval must not be consumed")
	}
}

func TestApprovalSurvivesReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "approvals.json")
	s := New(path)
	id, err := s.Request("rm -rf build", "fs-delete", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if _, err := s.Approve(id); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	// A different process (fresh store reading the same file) must see it.
	other := New(path)
	if !other.Consume("rm -rf build") {
		t.Fatal("approval must persist across store instances")
	}
}

func TestListSkipsFinished(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Request("rm -rf a", "fs-delete", time.Minute); err != nil {
		t.Fatalf("Request: %v", err)
	}
	id, err := s.Request("rm -rf b", "fs-delete", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if _, err := s.Approve(id); err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if !s.Consume("rm -rf b") {
		t.Fatal("expected consume to succeed")
	}
	live, err := s.List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(live) != 1 || live[0].Command != "rm -rf a" {
		t.Fatalf("unexpected live entries: %+v", live)
	}
}

// A command keeps its ID between retries, so after an expired window another
// record with the same ID appears. Approve must target the freshest live one
// instead of failing on an old expired duplicate.
func TestApproveUsesFreshestDuplicate(t *testing.T) {
	s := newTestStore(t)
	clock := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	id, err := s.Request("rm -rf gena", "fs-delete", 10*time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	old := clock.Add(-time.Hour)
	// Legacy layout: two records with one ID, the older one already expired.
	s.mu.Lock()
	err = s.saveLocked([]Entry{
		{ID: id, Command: "rm -rf gena", Class: "fs-delete", State: StatePending, Created: old, Expires: old.Add(time.Minute)},
		{ID: id, Command: "rm -rf gena", Class: "fs-delete", State: StatePending, Created: clock, Expires: clock.Add(10 * time.Minute)},
	})
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("saveLocked: %v", err)
	}

	entry, err := s.Approve(id)
	if err != nil {
		t.Fatalf("Approve with expired duplicate: %v", err)
	}
	if entry.State != StateApproved {
		t.Fatalf("unexpected state %q", entry.State)
	}
	if !s.Consume("rm -rf gena") {
		t.Fatal("approved command must be consumable")
	}
}

func TestApproveExpiredOnly(t *testing.T) {
	s := newTestStore(t)
	clock := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	id, err := s.Request("rm -rf gena", "fs-delete", time.Minute)
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	clock = clock.Add(2 * time.Minute)
	if _, err := s.Approve(id); !errors.Is(err, ErrExpired) {
		t.Fatalf("expired approval must fail with ErrExpired, got %v", err)
	}
}

func TestRequestPrunesExpiredDuplicates(t *testing.T) {
	s := newTestStore(t)
	clock := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }

	if _, err := s.Request("rm -rf gena", "fs-delete", time.Minute); err != nil {
		t.Fatalf("Request: %v", err)
	}
	clock = clock.Add(2 * time.Minute)
	if _, err := s.Request("rm -rf gena", "fs-delete", 10*time.Minute); err != nil {
		t.Fatalf("Request retry: %v", err)
	}

	s.mu.Lock()
	entries := s.loadLocked()
	s.mu.Unlock()
	if len(entries) != 1 {
		t.Fatalf("expired duplicate must be pruned, got %+v", entries)
	}
}

func TestNormalizeIDStripsFramingPunctuation(t *testing.T) {
	cases := map[string]string{
		"423873d1":       "423873d1",
		"`423873d1`,":    "423873d1",
		"\"ABCD1234\".":  "abcd1234",
		"'X1':":          "x1",
		"(9f8e7d6c)":     "9f8e7d6c",
		"  ABCD  ":       "abcd",
		"id-with.dots":   "id-with.dots", // середина не трогается
		"[br4ck3t5],":    "br4ck3t5",
	}
	for in, want := range cases {
		if got := normalizeID(in); got != want {
			t.Errorf("normalizeID(%q) = %q, want %q", in, got, want)
		}
	}
}

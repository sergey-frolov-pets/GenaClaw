package approvals

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func countLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	return strings.Count(string(data), "\n")
}

// TestDedupedRequestIsAudited guards the audit trail: a repeated identical
// pending request is deduped, but the attempt must still leave a trace,
// otherwise a loop of retries looks like a single request in the log.
func TestDedupedRequestIsAudited(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))

	for i := 0; i < 3; i++ {
		if _, err := s.Request("rm -rf dist", "fs-delete", time.Minute); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}

	if got := countLines(t, s.logPath); got != 3 {
		t.Fatalf("want 3 audit lines (one per attempt), got %d", got)
	}

	data, err := os.ReadFile(s.logPath)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if !strings.Contains(lines[0], "\trequest\t") {
		t.Fatalf("first line should be a fresh request, got %q", lines[0])
	}
	if !strings.Contains(lines[1], "\trequest-reuse\t") {
		t.Fatalf("second line should be marked request-reuse, got %q", lines[1])
	}
}

// TestDedupedRequestRefreshesEntry keeps the dedupe semantics intact: the
// window is extended rather than a second entry created.
func TestDedupedRequestRefreshesEntry(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))

	first, err := s.Request("rm -rf dist", "fs-delete", time.Minute)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	second, err := s.Request("rm -rf dist", "fs-delete", 10*time.Minute)
	if err != nil {
		t.Fatalf("dedupe: %v", err)
	}
	if first != second {
		t.Fatalf("want same id, got %q vs %q", first, second)
	}
	list, err := s.List()
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("want 1 entry, got %d", len(list))
	}
}

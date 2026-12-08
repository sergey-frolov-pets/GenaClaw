package approvals

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// auditLineCount counts non-empty lines in a log file.
func auditLineCount(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			n++
		}
	}
	return n
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("%s must not exist, stat err = %v", path, err)
	}
}

// The audit log grew without bound; past the size limit the store must start a
// new file and keep the old one as approvals.log.1.
func TestAuditLogRotatesAtLimit(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))
	// A window that fits three records, so six requests rotate exactly once and
	// every record must survive across the two files.
	s.auditMax = 600

	cmd := strings.Repeat("x", 180)
	for i := 0; i < 6; i++ {
		// Vary the command: Request dedupes an identical pending request and
		// then does not append an audit line.
		if _, err := s.Request(cmd+strconv.Itoa(i), "fs-delete", time.Minute); err != nil {
			t.Fatalf("Request %d: %v", i, err)
		}
	}

	rotated := s.logPath + ".1"
	if _, err := os.Stat(rotated); err != nil {
		t.Fatalf("expected rotated log: %v", err)
	}
	fi, err := os.Stat(s.logPath)
	if err != nil {
		t.Fatalf("stat current log: %v", err)
	}
	// Rotation happens before the append, so the live file may hold one record
	// more than the limit — but never a second full window.
	if fi.Size() > 600+300 {
		t.Fatalf("current log not rotated down: %d bytes", fi.Size())
	}
	if n := auditLineCount(t, rotated); n == 0 {
		t.Fatal("rotated log is empty")
	}
	if n := auditLineCount(t, s.logPath); n == 0 {
		t.Fatal("current log lost the newest record")
	}
	// Nothing may be dropped silently: all six records survive across files.
	if got := auditLineCount(t, rotated) + auditLineCount(t, s.logPath); got != 6 {
		t.Fatalf("want 6 records total, got %d", got)
	}
}

func TestAuditRotationKeepsGenerations(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))
	s.auditMax = 200

	cmd := strings.Repeat("y", 180)
	for i := 0; i < 12; i++ {
		if _, err := s.Request(cmd+strconv.Itoa(i), "fs-delete", time.Minute); err != nil {
			t.Fatalf("Request %d: %v", i, err)
		}
	}

	for _, gen := range []string{".1", ".2"} {
		if _, err := os.Stat(s.logPath + gen); err != nil {
			t.Fatalf("generation %s missing: %v", gen, err)
		}
	}
	mustNotExist(t, s.logPath+".3")
}

func TestAuditLogNotRotatedBelowLimit(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))
	s.auditMax = 1 << 20

	for i := 0; i < 3; i++ {
		if _, err := s.Request("echo "+strconv.Itoa(i), "shell", time.Minute); err != nil {
			t.Fatalf("Request %d: %v", i, err)
		}
	}
	mustNotExist(t, s.logPath+".1")
}

// Rotation must not fail when an intermediate generation is missing.
func TestAuditRotationToleratesMissingGenerations(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))
	s.auditMax = 1

	if err := os.WriteFile(s.logPath, []byte("line\n"), 0o600); err != nil {
		t.Fatalf("seed log: %v", err)
	}
	s.rotateAuditLocked()

	data, err := os.ReadFile(s.logPath + ".1")
	if err != nil {
		t.Fatalf("generation .1 missing after rotation: %v", err)
	}
	if string(data) != "line\n" {
		t.Fatalf("unexpected rotated content: %q", data)
	}
	mustNotExist(t, s.logPath+".2")
}

// rotateAuditLocked must be a no-op before the limit is reached.
func TestAuditRotationNoopBelowLimit(t *testing.T) {
	dir := t.TempDir()
	s := New(filepath.Join(dir, "approvals.json"))
	if err := os.WriteFile(s.logPath, []byte("line\n"), 0o600); err != nil {
		t.Fatalf("seed log: %v", err)
	}
	s.rotateAuditLocked()
	if _, err := os.Stat(s.logPath); err != nil {
		t.Fatalf("log must stay in place: %v", err)
	}
	mustNotExist(t, s.logPath+".1")
}

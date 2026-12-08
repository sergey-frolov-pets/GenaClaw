package tools

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points the approval store at a temp file for the whole package.
//
// NewExecTool wires the exec tool to approvals.DefaultStore(), which resolves to
// ~/.picoclaw/approvals.json. Without this isolation every test command that
// needs confirmation (and every audit line) is written into the live store and
// the live approvals.log — test junk mixed into a real security trail.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "picoclaw-tools-test-")
	if err != nil {
		os.Exit(1)
	}
	_ = os.Setenv("PICOCLAW_APPROVALS_PATH", filepath.Join(dir, "approvals.json"))

	code := m.Run()

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

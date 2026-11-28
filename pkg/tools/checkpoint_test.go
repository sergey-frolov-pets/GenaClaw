package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sipeed/picoclaw/pkg/checkpoint"
)

type fakeFileTool struct {
	name    string
	content string
	fail    bool
}

func (f *fakeFileTool) Name() string               { return f.name }
func (f *fakeFileTool) Description() string        { return "fake" }
func (f *fakeFileTool) Parameters() map[string]any { return map[string]any{} }

func (f *fakeFileTool) Execute(_ context.Context, args map[string]any) *ToolResult {
	path, _ := args["path"].(string)
	if f.fail {
		return ErrorResult("boom")
	}
	if err := os.WriteFile(path, []byte(f.content), 0o644); err != nil {
		return ErrorResult(err.Error())
	}
	return NewToolResult("written")
}

func TestCheckpointedToolSnapsPreviousContent(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(target, []byte("old content"), 0o644); err != nil {
		t.Fatal(err)
	}
	store := checkpoint.NewStore(filepath.Join(dir, "cp"))

	tool := WrapWithCheckpoints(&fakeFileTool{name: "write_file", content: "new content"},
		dir, store)
	res := tool.Execute(context.Background(), map[string]any{"path": target})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}

	entries, err := store.List(0)
	if err != nil || len(entries) != 1 {
		t.Fatalf("want 1 snapshot, got %d (%v)", len(entries), err)
	}
	data, err := store.Content(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "old content" {
		t.Fatalf("snapshot = %q, want old content", data)
	}

	// rendering the snapshot back must restore the old bytes
	if _, err := store.Restore(entries[0].ID, target, true); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "old content" {
		t.Fatalf("restored = %q", got)
	}
}

func TestCheckpointedToolSkipsFailedAndNewFiles(t *testing.T) {
	dir := t.TempDir()
	store := checkpoint.NewStore(filepath.Join(dir, "cp"))

	failing := WrapWithCheckpoints(&fakeFileTool{name: "edit_file", fail: true}, dir, store)
	failing.Execute(context.Background(), map[string]any{"path": filepath.Join(dir, "a.txt")})

	creating := WrapWithCheckpoints(&fakeFileTool{name: "write_file", content: "x"}, dir, store)
	creating.Execute(context.Background(), map[string]any{"path": filepath.Join(dir, "new.txt")})

	entries, _ := store.List(0)
	if len(entries) != 0 {
		t.Fatalf("want no snapshots, got %d", len(entries))
	}
	if _, err := os.Stat(filepath.Join(dir, "cp", "a.txt")); err == nil {
		t.Fatal("failed edit must leave no snapshot")
	}
}

func TestWrapWithCheckpointsLeavesOtherToolsAlone(t *testing.T) {
	inner := &fakeFileTool{name: "read_file"}
	got := WrapWithCheckpoints(inner, t.TempDir(), checkpoint.NewStore(t.TempDir()))
	if got != Tool(inner) {
		t.Fatal("non-writing tools must not be wrapped")
	}
	if WrapWithCheckpoints(inner, t.TempDir(), nil) != Tool(inner) {
		t.Fatal("nil store must not wrap")
	}
}

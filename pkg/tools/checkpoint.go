package tools

import (
	"context"
	"os"
	"path/filepath"

	"github.com/sipeed/picoclaw/pkg/checkpoint"
)

// checkpointableTools are the tools whose successful run replaces file content.
var checkpointableTools = map[string]bool{
	"write_file":  true,
	"edit_file":   true,
	"append_file": true,
}

// CheckpointedTool wraps a file-writing tool and stores the previous file
// content before the tool mutates it, so the change can be rolled back with
// `picoclaw checkpoint restore <id>`.
type CheckpointedTool struct {
	inner     Tool
	workspace string
	store     *checkpoint.Store
}

// WrapWithCheckpoints returns inner wrapped in snapshotting. A nil store means
// no wrapping — the original tool is returned unchanged.
func WrapWithCheckpoints(inner Tool, workspace string, store *checkpoint.Store) Tool {
	if store == nil || inner == nil || !checkpointableTools[inner.Name()] {
		return inner
	}
	return &CheckpointedTool{inner: inner, workspace: workspace, store: store}
}

func (t *CheckpointedTool) Name() string               { return t.inner.Name() }
func (t *CheckpointedTool) Description() string        { return t.inner.Description() }
func (t *CheckpointedTool) Parameters() map[string]any { return t.inner.Parameters() }

func (t *CheckpointedTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	path, _ := args["path"].(string)
	abs := t.resolve(path)

	// Read the current content before the inner tool writes: that is the
	// version a restore should bring back.
	var before []byte
	hadFile := false
	if abs != "" {
		if info, err := os.Stat(abs); err == nil && info.Mode().IsRegular() &&
			info.Size() <= checkpoint.MaxSnapshotSize {
			if data, err := os.ReadFile(abs); err == nil {
				before = data
				hadFile = true
			}
		}
	}

	res := t.inner.Execute(ctx, args)
	if res == nil || res.IsError || !hadFile {
		return res
	}

	entry, err := t.store.Snap(abs, before, t.inner.Name())
	if err != nil {
		// Snapshotting is best-effort: never fail a successful edit because of it.
		return res
	}
	_, _ = t.store.Prune()

	res.ForLLM += "\n[checkpoint " + entry.ID + " created; restore with `picoclaw checkpoint restore " +
		entry.ID + "`]"
	return res
}

func (t *CheckpointedTool) resolve(path string) string {
	if path == "" || t.workspace == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Clean(filepath.Join(t.workspace, path))
}

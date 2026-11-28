package commands

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// restoreCommand rolls a file back to the content saved by the checkpoint
// wrapper before a write_file/edit_file/append_file call. Without arguments it
// lists the most recent snapshots, so the user can pick an id.
func restoreCommand() Definition {
	return Definition{
		Name:        "restore",
		Description: "Roll a file back to its last checkpoint (no args: list snapshots)",
		Usage:       "/restore [<id>]",
		Handler:     handleRestore,
	}
}

const restoreListLimit = 8

func handleRestore(_ context.Context, req Request, rt *Runtime) error {
	if rt == nil || rt.Checkpoints == nil {
		return req.Reply("Checkpoints are disabled. Enable tools.checkpoints in config.json.")
	}
	parts := strings.Fields(req.Text)
	args := parts[1:]
	var id string
	for _, a := range args {
		switch a {
		case "--force", "-f", "list", "ls":
			// accepted for muscle memory; rollback always overwrites in chat
		default:
			if id == "" {
				id = a
			}
		}
	}

	if id == "" {
		return req.Reply(restoreListText(rt))
	}

	// A rollback in chat always means "the current content is the mistake", so
	// the command overwrites by default. The content being replaced is saved
	// first, which keeps the operation reversible one step further back.
	backupID := ""
	if e, err := rt.Checkpoints.Get(id); err == nil {
		if current, err := os.ReadFile(e.Path); err == nil {
			if b, err := rt.Checkpoints.Snap(e.Path, current, "restore-prev"); err == nil {
				backupID = b.ID
			}
		}
	}

	entry, err := rt.Checkpoints.Restore(id, "", true)
	if err != nil {
		return req.Reply("Restore failed: " + err.Error())
	}
	msg := fmt.Sprintf("Restored %s from checkpoint %s (%s before: %s).",
		entry.Path, shortID(entry.ID), entry.Tool, entry.CreatedAt.Format("02.01 15:04"))
	if backupID != "" {
		msg += fmt.Sprintf("\nThe replaced version is kept as %s — undo with /restore %s.",
			shortID(backupID), shortID(backupID))
	}
	return req.Reply(msg)
}

func restoreListText(rt *Runtime) string {
	entries, err := rt.Checkpoints.List(restoreListLimit)
	if err != nil {
		return "Failed to read checkpoints: " + err.Error()
	}
	if len(entries) == 0 {
		return "No checkpoints yet."
	}
	var b strings.Builder
	b.WriteString("Recent checkpoints (newest first):\n")
	for _, e := range entries {
		b.WriteString(fmt.Sprintf("  %s  %s  %s  %s\n",
			shortID(e.ID), shortPath(e.Path), humanSize(e.Size),
			e.CreatedAt.Format("02.01 15:04")))
	}
	b.WriteString("Roll back: /restore <id>")
	return b.String()
}

func shortID(id string) string {
	if i := strings.LastIndex(id, "-"); i > 0 && len(id)-i-1 > 4 {
		return id[i+1:]
	}
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func shortPath(p string) string {
	dir, base := filepath.Split(p)
	if len(dir) > 28 {
		dir = "…" + dir[len(dir)-27:]
	}
	return filepath.Join(dir, base)
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%dB", n)
	}
}

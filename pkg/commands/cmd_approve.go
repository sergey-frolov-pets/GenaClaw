package commands

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/approvals"
)

// approveCommand lets the user release one pending shell command for a single
// execution. The approval is bound to the exact command text and expires after
// approvals.DefaultTTL; it can never be granted by the model itself.
func approveCommand() Definition {
	return Definition{
		Name:        "approve",
		Description: "Approve a pending shell command once",
		Usage:       "/approve <id>",
		Handler: func(ctx context.Context, req Request, rt *Runtime) error {
			return handleApprovalReply(ctx, req, rt, true)
		},
	}
}

// denyCommand discards a pending shell command approval for good.
func denyCommand() Definition {
	return Definition{
		Name:        "deny",
		Description: "Deny a pending shell command",
		Usage:       "/deny <id>",
		Handler: func(ctx context.Context, req Request, rt *Runtime) error {
			return handleApprovalReply(ctx, req, rt, false)
		},
	}
}

func handleApprovalReply(ctx context.Context, req Request, rt *Runtime, approve bool) error {
	store := approvals.DefaultStore()
	id := ""
	if parts := strings.Fields(req.Text); len(parts) > 1 {
		id = parts[1]
	}
	if id == "" {
		return req.Reply(pendingApprovalsText(store))
	}

	entry, err := store.Approve(id)
	if !approve {
		entry, err = store.Deny(id)
	}
	switch {
	case errors.Is(err, approvals.ErrNotFound):
		return req.Reply(fmt.Sprintf("No approval request with id %q (expired or unknown).", id))
	case errors.Is(err, approvals.ErrExpired):
		return req.Reply(fmt.Sprintf("Approval request %q expired. Ask for the command again.", id))
	case errors.Is(err, approvals.ErrState):
		return req.Reply(fmt.Sprintf("Approval request %q is no longer pending.", id))
	case err != nil:
		return req.Reply("Approval failed: " + err.Error())
	}

	verb := "approved"
	if !approve {
		verb = "denied"
	}
	if !approve {
		return req.Reply(fmt.Sprintf(
			"Command denied (class %s, id %s): %s.\n%s",
			verb, entry.Class, entry.ID, truncateCommand(entry.Command, 200),
		))
	}

	// Approved: execute immediately and return the real output instead of
	// asking the user to re-run the command by hand.
	if rt != nil && rt.ExecuteCommand != nil {
		output, ok := rt.ExecuteCommand(ctx, entry.Command)
		if ok {
			return req.Reply(fmt.Sprintf(
				"Command %s (class %s, id %s): %s\n\nOutput:\n%s",
				verb, entry.Class, entry.ID, truncateCommand(entry.Command, 200),
				output,
			))
		}
		return req.Reply(fmt.Sprintf(
			"Command %s (class %s, id %s): %s\n\nApproved, but execution failed — run the same command again to retry.",
			verb, entry.Class, entry.ID, truncateCommand(entry.Command, 200),
		))
	}
	return req.Reply(fmt.Sprintf(
		"Command %s (class %s, id %s): %s.\n%s\nRun the same command again to execute it.",
		verb, entry.Class, entry.ID, truncateCommand(entry.Command, 200),
		approvalOutcomeHint(approve),
	))
}

func approvalOutcomeHint(approve bool) string {
	if approve {
		return "Valid for one execution within 10 minutes."
	}
	return "It will not run."
}

func pendingApprovalsText(store *approvals.Store) string {
	entries, err := store.List()
	if err != nil {
		return "Could not read pending approvals: " + err.Error()
	}
	if len(entries) == 0 {
		return "No pending command approvals."
	}
	var b strings.Builder
	b.WriteString("Pending command approvals:\n")
	for _, e := range entries {
		fmt.Fprintf(&b, "- %s [%s] %s\n", e.ID, e.Class, truncateCommand(e.Command, 120))
	}
	b.WriteString("Reply /approve <id> or /deny <id>.")
	return b.String()
}

func truncateCommand(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

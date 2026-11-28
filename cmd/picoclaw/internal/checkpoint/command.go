package checkpoint

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	cp "github.com/sipeed/picoclaw/pkg/checkpoint"
)

// NewCheckpointCommand exposes the automatic file snapshots taken before
// write_file / edit_file / append_file.
func NewCheckpointCommand() *cobra.Command {
	var store *cp.Store

	cmd := &cobra.Command{
		Use:     "checkpoint",
		Aliases: []string{"cp"},
		Short:   "List and restore file snapshots taken before tool edits",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			cfg, err := internal.LoadConfig()
			if err != nil {
				return fmt.Errorf("error loading config: %w", err)
			}
			c := cfg.Tools.Checkpoints
			store = cp.NewStore(c.Dir).WithLimits(c.MaxCount, time.Duration(c.MaxAgeDays)*24*time.Hour)
			return nil
		},
	}

	cmd.AddCommand(
		newListCommand(func() *cp.Store { return store }),
		newRestoreCommand(func() *cp.Store { return store }),
		newPruneCommand(func() *cp.Store { return store }),
	)
	return cmd
}

func newListCommand(store func() *cp.Store) *cobra.Command {
	var limit int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recent snapshots",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			s := store()
			entries, err := s.List(limit)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if len(entries) == 0 {
				fmt.Fprintf(out, "no snapshots in %s\n", s.Dir())
				return nil
			}
			fmt.Fprintf(out, "%d snapshot(s) in %s\n", len(entries), s.Dir())
			for _, e := range entries {
				fmt.Fprintf(out, "  %-26s %s  %8d  %-11s %s\n",
					e.ID, e.CreatedAt.Format("2006-01-02 15:04:05"), e.Size, e.Tool, e.Path)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 20, "maximum number of entries")
	return cmd
}

func newRestoreCommand(store func() *cp.Store) *cobra.Command {
	var to string
	var force bool
	cmd := &cobra.Command{
		Use:   "restore <id>",
		Short: "Restore a file from a snapshot (id may be a unique prefix)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			e, err := store().Restore(args[0], to, force)
			if err != nil {
				return err
			}
			target := e.Path
			if strings.TrimSpace(to) != "" {
				target = to
			}
			fmt.Fprintf(cmd.OutOrStdout(), "restored %s from %s (%s)\n", target, e.ID, e.Tool)
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "write to this path instead of the original one")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite even if the file changed after the snapshot")
	return cmd
}

func newPruneCommand(store func() *cp.Store) *cobra.Command {
	return &cobra.Command{
		Use:   "prune",
		Short: "Delete snapshots older than max_age_days or beyond max_count",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			n, err := store().Prune()
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "removed %d snapshot(s)\n", n)
			return nil
		},
	}
}

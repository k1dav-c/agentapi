package hub

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/coder/agentapi/lib/hub"
	"github.com/coder/agentapi/lib/hubdb"
)

// restoreCmd is agentapi hub restore.
func restoreCmd() *cobra.Command {
	var statePath string
	cmd := &cobra.Command{
		Use:   "restore <snapshot>",
		Short: "Put a snapshot of the hub's database in place of the database",
		Long: "Restore a snapshot the hub took (backups next to its database, e.g. ~/.agentapi/hub/backups/hub-<UTC time>.db). " +
			"Stop the hub first: restore refuses while a hub has the database open. It checks that the snapshot is a " +
			"whole hub database of this hub's schema or an older one, keeps the database it replaces beside it as " +
			"<database>.before-restore-<UTC time>, and copies the snapshot in. Start the hub again afterwards.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			if statePath == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					return fmt.Errorf("find the home directory: %w (set --state)", err)
				}
				statePath = filepath.Join(home, ".agentapi", "hub", "instances.json")
			}
			path := hub.DatabasePath(statePath)
			aside, err := hubdb.Restore(path, args[0], time.Now())
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			_, _ = fmt.Fprintf(out, "Restored %s into %s.\n", args[0], path)
			if aside != "" {
				_, _ = fmt.Fprintf(out, "The database before the restore is at %s; delete it once the hub runs as it should.\n", aside)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&statePath, "state", "", "The hub's --state: the database restored is next to it, named after it (default ~/.agentapi/hub/instances.json, whose database is hub.db)")
	return cmd
}

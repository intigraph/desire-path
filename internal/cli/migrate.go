package cli

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var migrateCmd = &cobra.Command{
	Use:   "migrate",
	Short: "Create the local store or bring it to the current schema",
	Long: `Migrate creates the local store if it does not exist yet, or applies the
migrations it is missing, with no time limit. It is safe to run again: a
store that is already current is left as it is, and the command exits 0.

The hooks never create or migrate the store, because their time limit could
stop that work on every call. Until the store is current every hook call is
counted as a store_migrating miss (see dp stats). Run dp migrate once after
installing, or after an upgrade that adds a migration; dp init and every
ordinary non-hook command migrate the store too.`,
	Example: `  dp migrate
  dp migrate --json`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		if storeMode == "remote" {
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(map[string]any{"store": "remote", "migrated": false})
			}
			fmt.Println("Remote store: the server migrates its own store.")
			return nil
		}
		from, to, err := store.Migrate(dbPath)
		if err != nil {
			return fmt.Errorf("migrate the store at %s: %w", dbPath, err)
		}
		if jsonOutput {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(map[string]any{"path": dbPath, "from": from, "to": to, "migrated": from != to})
		}
		if from == to {
			fmt.Printf("Store %s is current (schema %d).\n", dbPath, to)
			return nil
		}
		fmt.Printf("Store %s: schema %d -> %d.\n", dbPath, from, to)
		return nil
	},
}

func init() {
	rootCmd.AddCommand(migrateCmd)
}

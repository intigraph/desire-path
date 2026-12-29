// Package cli defines the cobra command tree for the dp CLI.
package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/ingest"
	"github.com/scbrown/desire-path/internal/readuse"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var (
	dbPath     string
	jsonOutput bool
	storeMode  string
	remoteURL  string
)

func defaultDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "desires.db"
	}
	return filepath.Join(home, ".dp", "desires.db")
}

// rootCmd is the top-level dp command.
var rootCmd = &cobra.Command{
	Use:   "dp",
	Short: "Desire Path - track and analyze failed AI tool calls",
	Long: `dp collects, analyzes, and surfaces patterns from failed AI tool calls.
Failed tool calls are signals that reveal capabilities the AI expects to exist.
By tracking these "desires", developers can implement features or aliases so
future similar attempts succeed.

Data is stored in a SQLite database at ~/.dp/desires.db (configurable via
--db flag or dp config db_path). All output commands support --json for
machine-readable output.`,
	Example: `  # Ingest a tool call via source plugin
  echo '{"tool_name":"Read","session_id":"s1","cwd":"/tmp"}' | dp ingest --source claude-code

  # View recent desires and top patterns
  dp list --since 7d
  dp paths --top 10

  # Find similar known tools and create an alias
  dp similar read_file
  dp alias read_file Read

  # Set up automatic recording from Claude Code
  dp init --source claude-code`,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		// Receipt mode loads one strict snapshot for both routing and privacy.
		if cmd.Name() == "ingest" && agyReceipt {
			return
		}
		cfg, err := config.LoadFrom(configPath)
		if err != nil {
			return
		}
		if cfg.DBPath != "" && !cmd.Flags().Changed("db") {
			dbPath = cfg.DBPath
		}
		if cfg.DefaultFormat == "json" && !cmd.Flags().Changed("json") {
			jsonOutput = true
		}
		if cfg.StoreMode != "" && storeMode == "" {
			storeMode = cfg.StoreMode
		}
		if cfg.RemoteURL != "" && remoteURL == "" {
			remoteURL = cfg.RemoteURL
		}
		configureReadUse(cfg)
	},
}

func configureReadUse(cfg *config.Config) {
	// A bad [entity_use] table leaves the neutral classifier in place;
	// dp entity-use reports the error itself.
	if c, err := readuse.New(cfg.EntityUse); err == nil {
		ingest.SetReadUse(c)
	}
}

func init() {
	rootCmd.PersistentFlags().StringVar(&dbPath, "db", defaultDBPath(), "path to SQLite database")
	rootCmd.PersistentFlags().BoolVar(&jsonOutput, "json", false, "output in JSON format")
}

// openStore returns a store.Store based on the current configuration.
// When store_mode is "remote", it returns a RemoteStore pointing at remote_url.
// Otherwise it opens the local SQLite database.
func openStore() (store.Store, error) {
	if storeMode == "remote" {
		if remoteURL == "" {
			return nil, fmt.Errorf("store_mode is \"remote\" but remote_url is not set; use: dp config set remote_url <url>")
		}
		return store.NewRemote(remoteURL), nil
	}
	return store.New(dbPath)
}

// openHookStore is openStore for a tool-call hook under its time limit. A
// local store that does not exist yet or needs a migration is not created or
// migrated here: the miss is counted as store_migrating and an ordinary
// command, which has no time limit, does that work.
func openHookStore() (store.Store, error) {
	if storeMode == "remote" {
		return openStore()
	}
	s, err := store.NewCurrent(dbPath)
	if errors.Is(err, store.ErrNeedsMigration) {
		return nil, missed(missStoreMigrating, fmt.Errorf("%w; run \"dp migrate\" once to create or upgrade it", err))
	}
	if err != nil {
		return nil, missed(missStoreUnavailable, fmt.Errorf("open store: %w", err))
	}
	return s, nil
}

// openReadOnlyStore keeps report commands from creating or migrating a local DB.
// A configured remote store already exposes its existing read API.
func openReadOnlyStore() (store.Store, error) {
	if storeMode == "remote" {
		return openStore()
	}
	return store.NewReadOnly(dbPath)
}

// Execute runs the root command.
func Execute() error {
	return rootCmd.Execute()
}

package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/scbrown/desire-path/internal/source"
	"github.com/spf13/cobra"
)

var recordSource string

var recordCmd = &cobra.Command{
	Use:        "record",
	Short:      "Record a tool call from stdin (alias for dp ingest)",
	Deprecated: `use "dp ingest --source <name>" instead`,
	Long: `Record is a legacy alias for "dp ingest". It delegates entirely to
the ingest pipeline, creating an invocation record (and a desire when
the call is an error via dual-write).

Use "dp ingest --source <name>" directly for new integrations.`,
	Example: `  # Preferred: use dp ingest directly
  echo '{"tool_name":"Read","session_id":"s1","cwd":"/tmp"}' | dp ingest --source claude-code

  # Legacy alias (delegates to ingest):
  echo '{"tool_name":"run_tests","error":"not found"}' | dp record --source claude-code`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if recordSource == "" {
			names := source.Names()
			if len(names) == 0 {
				return fmt.Errorf("--source flag is required (no sources registered)")
			}
			return fmt.Errorf("--source flag is required (available: %s)", strings.Join(names, ", "))
		}

		if source.Get(recordSource) == nil {
			return fmt.Errorf("unknown source: %q", recordSource)
		}
		// dp init installs this command as a hook (Kiro's default, and older
		// Claude Code settings), so it takes the hook path of dp ingest: one
		// time limit, and it never creates or migrates the store.
		return runIngestCommand(os.Stderr, recordSource, "Recorded")
	},
}

func init() {
	recordCmd.Flags().StringVar(&recordSource, "source", "", "source plugin name (required)")
	rootCmd.AddCommand(recordCmd)
}

package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/scbrown/desire-path/internal/analyze"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

func init() {
	var since string
	var maxRecords, top int
	cmd := &cobra.Command{
		Use: "command-shapes", Args: cobra.NoArgs,
		Short:   "Rank recurring command argument patterns",
		Long:    "Group recorded desires by submitted shell command shape. Values are replaced with placeholders; declared idioms retain their spelling. Counts do not attribute failure to a member of a compound program. Distinct agents require declared agent metadata; sessions are not agents. Refuses over-cap inventories instead of emitting partial rankings. This read-only report does not publish graph facts or recruit jobs.",
		Example: "  dp command-shapes --since 7d --top 20 --json",
		RunE: func(cmd *cobra.Command, args []string) error {
			if maxRecords < 1 || maxRecords > 100000 {
				return fmt.Errorf("max-records must be between 1 and 100000")
			}
			if top < 1 {
				return fmt.Errorf("top must be positive")
			}
			start, err := parseSinceAt(since, time.Now())
			if err != nil {
				return err
			}
			s, err := openReadOnlyStore()
			if err != nil {
				return err
			}
			defer s.Close()
			desires, err := s.ListDesires(context.Background(), store.ListOpts{Since: start, Limit: maxRecords + 1})
			if err != nil {
				return err
			}
			if len(desires) > maxRecords {
				return fmt.Errorf("candidate inventory exceeds max-records; narrow --since or raise cap")
			}
			report := analyze.AggregateCommandShapes(desires)
			if len(report.Shapes) > top {
				report.Shapes = report.Shapes[:top]
			}
			if jsonOutput {
				return json.NewEncoder(os.Stdout).Encode(report)
			}
			table := NewTable(os.Stdout, "SHAPE", "COUNT", "AGENTS", "MISSING_AGENT", "LAST_SEEN")
			for _, shape := range report.Shapes {
				table.Row(shape.Shape, fmt.Sprint(shape.Count), fmt.Sprint(shape.Agents), fmt.Sprint(shape.MissingAgents), shape.LastSeen.UTC().Format(time.RFC3339))
			}
			table.Flush()
			fmt.Fprintf(os.Stderr, "UNKNOWN=%d excluded=%d\n", report.Unknown, report.Excluded)
			return nil
		},
	}
	cmd.Flags().StringVar(&since, "since", "7d", "RFC3339 start or positive duration")
	cmd.Flags().IntVar(&maxRecords, "max-records", 10000, "candidate inventory cap (1..100000)")
	cmd.Flags().IntVar(&top, "top", 20, "maximum shapes displayed")
	rootCmd.AddCommand(cmd)
}

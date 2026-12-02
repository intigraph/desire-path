package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var (
	listSince    string
	listSource   string
	listTool     string
	listCategory string
	listLimit    int
)

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List recent desires",
	Long: `List displays a table of recorded desires (failed AI tool calls).
Results are ordered by timestamp, newest first.`,
	Example: `  dp list
  dp list --since 7d
  dp list --source claude-code --limit 20
  dp list --tool read_file --since 24h
  dp list --category env-need
  dp list --json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		s, err := openStore()
		if err != nil {
			return fmt.Errorf("open store: %w", err)
		}
		defer s.Close()

		opts := store.ListOpts{
			Source:   listSource,
			ToolName: listTool,
			Category: listCategory,
			Limit:    listLimit,
		}

		if listSince != "" {
			since, err := parseSinceAt(listSince, time.Now())
			if err != nil {
				return fmt.Errorf("invalid --since value %q: %w", listSince, err)
			}
			opts.Since = since
		}

		desires, err := s.ListDesires(context.Background(), opts)
		if err != nil {
			return fmt.Errorf("list desires: %w", err)
		}

		if jsonOutput {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			if desires == nil {
				desires = []model.Desire{}
			}
			return enc.Encode(desires)
		}

		if len(desires) == 0 {
			fmt.Fprintln(os.Stderr, "No desires found.")
			return nil
		}

		tbl := NewTable(os.Stdout, "TIMESTAMP", "SOURCE", "TOOL", "ERROR")
		maxErr := tbl.Width() - 30
		if maxErr < 20 {
			maxErr = 20
		}
		for _, d := range desires {
			tbl.Row(
				d.Timestamp.Format(time.DateTime),
				d.Source,
				d.ToolName,
				truncate(d.Error, maxErr),
			)
		}
		return tbl.Flush()
	},
}

func init() {
	listCmd.Flags().StringVar(&listSince, "since", "", "show desires after RFC3339 time or within duration (e.g., 7d)")
	listCmd.Flags().StringVar(&listSource, "source", "", "filter by source")
	listCmd.Flags().StringVar(&listTool, "tool", "", "filter by tool name")
	listCmd.Flags().StringVar(&listCategory, "category", "", "filter by category (e.g., env-need)")
	listCmd.Flags().IntVar(&listLimit, "limit", 50, "maximum number of results")
	rootCmd.AddCommand(listCmd)
}

// parseDuration parses a duration string that supports d (days), h (hours), m (minutes), s (seconds).
func parseDuration(s string) (time.Duration, error) {
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	// Handle "d" suffix for days, which time.ParseDuration doesn't support.
	if strings.HasSuffix(s, "d") {
		numStr := s[:len(s)-1]
		days, err := strconv.Atoi(numStr)
		if err != nil {
			return 0, fmt.Errorf("invalid day count %q", numStr)
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(s)
}

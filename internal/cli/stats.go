package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var showInvocations bool

var statsCmd = &cobra.Command{
	Use:   "stats",
	Short: "Show summary statistics about recorded desires",
	Long: `Display a summary of desire-path data including total desires,
unique tool names, top sources, most common desires, date range,
and recent activity counts.

Use --invocations to display invocation statistics instead: total
invocations, unique tools, top sources, top tools, and time windows.`,
	Example: `  dp stats
  dp stats --invocations
  dp stats --invocations --json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		// Missed hook records live in a local counter file, not the store,
		// so they are read first and shown even when the store is not.
		misses, missErr := readHookMisses(hookMissPath(), time.Now())
		if missErr != nil {
			fmt.Fprintf(os.Stderr, "dp: missed-record counter unreadable: %v\n", missErr)
		}

		waiting, spoolErr := readSpool(spoolPath())
		if spoolErr != nil {
			fmt.Fprintf(os.Stderr, "dp: waiting calls unreadable: %v\n", spoolErr)
		}

		// A store that hooks cannot record to is reported, not migrated
		// here: dp migrate does that, and says so.
		var schema *storeSchema
		if storeMode != "remote" {
			st, err := store.Status(dbPath)
			if err != nil {
				return fmt.Errorf("open store: %w", err)
			}
			schema = newStoreSchema(st, hookMissPath())
			// A store that does not exist yet is created below: that is
			// quick at any size. An older one is reported, since its
			// migration can take long on a large store.
			if schema.NeedsMigration && st.Exists {
				if jsonOutput && showInvocations {
					return printInvocationStatsJSON(store.InvocationStatsResult{}, misses, waiting, schema)
				}
				if jsonOutput {
					return printStatsJSON(store.Stats{}, misses, waiting, schema)
				}
				printStoreSchemaText(os.Stdout, schema)
				printHookMissesText(os.Stdout, misses)
				printSpoolText(os.Stdout, waiting)
				return nil
			}
		}

		s, err := openStore()
		if err != nil {
			return fmt.Errorf("open store: %w", err)
		}
		defer s.Close()
		if schema != nil && schema.NeedsMigration {
			// Created just now.
			created := schema
			if st, err := store.Status(dbPath); err == nil {
				schema = &storeSchema{SchemaStatus: st, Created: true, MigratingMisses: created.MigratingMisses}
			}
			if !jsonOutput && created.MigratingMisses > 0 {
				fmt.Printf("Store created at %s: hooks record from now on. %d calls were missed as store_migrating before it existed.\n\n", dbPath, created.MigratingMisses)
			}
		}

		if showInvocations {
			ist, err := s.InvocationStats(context.Background())
			if err != nil {
				return fmt.Errorf("get invocation stats: %w", err)
			}
			if jsonOutput {
				return printInvocationStatsJSON(ist, misses, waiting, schema)
			}
			printInvocationStatsText(ist)
			printHookMissesText(os.Stdout, misses)
			printSpoolText(os.Stdout, waiting)
			return nil
		}

		st, err := s.Stats(context.Background())
		if err != nil {
			return fmt.Errorf("get stats: %w", err)
		}

		if jsonOutput {
			return printStatsJSON(st, misses, waiting, schema)
		}
		printStatsText(st)
		printHookMissesText(os.Stdout, misses)
		printSpoolText(os.Stdout, waiting)
		return nil
	},
}

func init() {
	statsCmd.Flags().BoolVar(&showInvocations, "invocations", false, "show invocation statistics instead of desire statistics")
	rootCmd.AddCommand(statsCmd)
}

func printStatsJSON(st store.Stats, misses HookMissStats, waiting SpoolStats, schema *storeSchema) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		store.Stats
		HookMisses HookMissStats `json:"hook_misses"`
		HookSpool  SpoolStats    `json:"hook_spool"`
		Store      *storeSchema  `json:"store,omitempty"`
	}{st, misses, waiting, schema})
}

// storeSchema is the store part of dp stats: whether hooks can record to the
// local store, and what they missed while they could not.
type storeSchema struct {
	store.SchemaStatus
	NeedsMigration bool `json:"needs_migration"`
	// Created says this run of dp stats created the store.
	Created bool `json:"created,omitempty"`
	// MigratingMisses counts store_migrating misses since the store was last
	// written (all of them for a store that does not exist yet).
	MigratingMisses int    `json:"store_migrating_misses"`
	Remedy          string `json:"remedy,omitempty"`
}

func newStoreSchema(st store.SchemaStatus, missPath string) *storeSchema {
	s := &storeSchema{SchemaStatus: st, NeedsMigration: st.NeedsMigration()}
	if s.NeedsMigration {
		s.Remedy = "run dp migrate"
		n, err := countMigratingMisses(missPath, st.LastWrite)
		if err != nil {
			fmt.Fprintf(os.Stderr, "dp: missed-record counter unreadable: %v\n", err)
		}
		s.MigratingMisses = n
	}
	return s
}

// printStoreSchemaText prints the line dp stats shows while hooks cannot
// record because the store is missing or older than this release.
func printStoreSchemaText(w io.Writer, s *storeSchema) {
	fmt.Fprintf(w, "Store needs migration (schema %d, this release needs %d): hooks record nothing until it is migrated. %d calls missed as store_migrating since %s. Remedy: run dp migrate.\n",
		s.Version, s.Current, s.MigratingMisses, s.LastWrite.UTC().Format(time.RFC3339))
}

func printStatsText(st store.Stats) {
	color := isTTY(os.Stdout)

	fmt.Printf("Total desires:      %d\n", st.TotalDesires)
	fmt.Printf("Unique tool names:  %d\n", st.UniquePaths)

	if st.TotalDesires == 0 {
		return
	}

	fmt.Println()

	// Date range.
	fmt.Printf("Date range:         %s to %s\n",
		st.Earliest.Format("2006-01-02"), st.Latest.Format("2006-01-02"))

	// Recent activity.
	fmt.Println()
	fmt.Printf("Last 24h:           %d\n", st.Last24h)
	fmt.Printf("Last 7d:            %d\n", st.Last7d)
	fmt.Printf("Last 30d:           %d\n", st.Last30d)

	// Top sources.
	if len(st.TopSources) > 0 {
		fmt.Println()
		fmt.Println(bold("Top sources:", color))

		// Sort sources by count descending for consistent output.
		type kv struct {
			key string
			val int
		}
		var sorted []kv
		for k, v := range st.TopSources {
			sorted = append(sorted, kv{k, v})
		}
		sort.Slice(sorted, func(i, j int) bool {
			if sorted[i].val != sorted[j].val {
				return sorted[i].val > sorted[j].val
			}
			return sorted[i].key < sorted[j].key
		})
		for _, s := range sorted {
			fmt.Printf("  %-20s %d\n", s.key, s.val)
		}
	}

	// Top desires.
	if len(st.TopDesires) > 0 {
		fmt.Println()
		fmt.Println(bold("Top desires:", color))
		for _, d := range st.TopDesires {
			fmt.Printf("  %-20s %d\n", d.Name, d.Count)
		}
	}
}

func printInvocationStatsJSON(ist store.InvocationStatsResult, misses HookMissStats, waiting SpoolStats, schema *storeSchema) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		store.InvocationStatsResult
		HookMisses HookMissStats `json:"hook_misses"`
		HookSpool  SpoolStats    `json:"hook_spool"`
		Store      *storeSchema  `json:"store,omitempty"`
	}{ist, misses, waiting, schema})
}

func printInvocationStatsText(ist store.InvocationStatsResult) {
	color := isTTY(os.Stdout)

	fmt.Printf("Total invocations:  %d\n", ist.Total)
	fmt.Printf("Unique tools:       %d\n", ist.UniqueTools)

	if ist.Total == 0 {
		return
	}

	fmt.Println()

	// Date range.
	fmt.Printf("Date range:         %s to %s\n",
		ist.Earliest.Format("2006-01-02"), ist.Latest.Format("2006-01-02"))

	// Recent activity.
	fmt.Println()
	fmt.Printf("Last 24h:           %d\n", ist.Last24h)
	fmt.Printf("Last 7d:            %d\n", ist.Last7d)
	fmt.Printf("Last 30d:           %d\n", ist.Last30d)

	// Top sources.
	if len(ist.TopSources) > 0 {
		fmt.Println()
		fmt.Println(bold("Top sources:", color))
		for _, s := range ist.TopSources {
			fmt.Printf("  %-20s %d\n", s.Name, s.Count)
		}
	}

	// Top tools.
	if len(ist.TopTools) > 0 {
		fmt.Println()
		fmt.Println(bold("Top tools:", color))
		for _, t := range ist.TopTools {
			fmt.Printf("  %-20s %d\n", t.Name, t.Count)
		}
	}
}

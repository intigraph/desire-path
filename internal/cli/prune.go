package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var (
	pruneDays   int
	pruneDryRun bool
	pruneVacuum bool
	pruneNow    = time.Now // tests set the clock
)

var pruneCmd = &cobra.Command{
	Use:   "prune",
	Short: "Drop stored response text older than the retention",
	Long: `Prune drops the response text (tool_response, and the tool_output, result,
output, aggregated_output, stdout and stderr copies) from the metadata of
invocations, and of the desires that carry it, recorded more than
response_retention_days days ago. The row stays, with its tool, session,
outcome, timing and input: each dropped value leaves its size as
<key>_bytes, and the row gains response_pruned, the time of the prune. Counts,
failure rates and sizes still work.

Retention is off by default (response_retention_days = 0 keeps responses
for good); dp prune then does nothing. --days overrides the setting for one
run. Both take at most 36500 days (100 years); dp prune refuses a larger
or negative value and drops nothing. A hook never prunes: only this command does.

When the entity-use export is enabled ([entity_use] enabled = true), it reads
the stored responses, so it has to run first. dp prune refuses when the last
finished export (the <db>.entity-use.json mark) has not read up to the
cutoff, and never touches an invocation written after that export started.

Dropping text frees pages inside the database file but does not shrink the
file. --vacuum then rebuilds it (VACUUM), which needs free disk space about
the size of the database and holds the write lock while it runs, so hook
calls that arrive meanwhile wait or are counted as missed. A rebuild may
renumber rows, so --vacuum first removes the export mark: when the export is
enabled, run dp entity-use again before the next prune.

The report gives the rows touched, the metadata bytes of those rows before
and after, the response bytes dropped, and the database size before and after.`,
	Example: `  # Keep 30 days of response text, then prune
  dp config response_retention_days 30
  dp entity-use --jobs <job-record-dir> > entity-use.tsv   # when enabled
  dp prune

  # See what a 30-day prune would drop, without writing
  dp prune --days 30 --dry-run

  # Prune, then return the freed space to the disk
  dp prune --vacuum --json`,
	Args:         cobra.NoArgs,
	SilenceUsage: true,
	RunE:         runPrune,
}

func init() {
	pruneCmd.Flags().IntVar(&pruneDays, "days", -1, "retention in days for this run (default: response_retention_days)")
	pruneCmd.Flags().BoolVar(&pruneDryRun, "dry-run", false, "report what would be dropped and write nothing")
	pruneCmd.Flags().BoolVar(&pruneVacuum, "vacuum", false, "after pruning, rebuild the database file so it shrinks")
	rootCmd.AddCommand(pruneCmd)
}

// pruneReport is the --json output of dp prune.
type pruneReport struct {
	Path          string            `json:"path"`
	RetentionDays int               `json:"retention_days"`
	Cutoff        *time.Time        `json:"cutoff,omitempty"`
	DryRun        bool              `json:"dry_run"`
	Pruned        store.PruneResult `json:"pruned"`
	SizeBefore    store.SizeInfo    `json:"size_before"`
	SizeAfter     store.SizeInfo    `json:"size_after"`
	Vacuumed      bool              `json:"vacuumed"`
}

func runPrune(cmd *cobra.Command, _ []string) error {
	if storeMode == "remote" {
		return fmt.Errorf("dp prune works on a local database; run it on the host that serves the store")
	}
	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		return err
	}
	days, from := cfg.ResponseRetentionDays, "response_retention_days"
	if cmd.Flags().Changed("days") {
		days, from = pruneDays, "--days"
	}
	if days < 0 || days > config.MaxResponseRetentionDays {
		return fmt.Errorf("%s is %d: it must be from 1 to %d days, or 0 to keep responses for good (no response text was dropped)", from, days, config.MaxResponseRetentionDays)
	}
	report := pruneReport{Path: dbPath, RetentionDays: days, DryRun: pruneDryRun}
	out := cmd.OutOrStdout()
	if days == 0 && !pruneVacuum {
		if jsonOutput {
			return writePruneJSON(out, report)
		}
		fmt.Fprintln(out, "Retention is off (response_retention_days = 0): no response text dropped.")
		return nil
	}

	now := pruneNow().UTC()
	var opts store.PruneOptions
	if days > 0 {
		cutoff, err := pruneCutoff(now, days)
		if err != nil {
			return err
		}
		report.Cutoff = &cutoff
		opts = store.PruneOptions{Before: cutoff, DryRun: pruneDryRun, Now: now}
		if cfg.EntityUse != nil && cfg.EntityUse.Enabled {
			mark, ok, err := readExportMark(dbPath)
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("the entity-use export is enabled and has not run over this database, or not since it was last vacuumed; run dp entity-use first, then dp prune (no response text was dropped)")
			}
			if mark.SchemaVersion == 0 {
				return fmt.Errorf("the entity-use export mark does not say which row numbering it read; run dp entity-use again, then dp prune (no response text was dropped)")
			}
			if mark.Until.Before(cutoff) {
				return fmt.Errorf("the entity-use export has read rows only up to %s, before the cutoff %s; run dp entity-use first, then dp prune (no response text was dropped)",
					mark.Until.Format(time.RFC3339), cutoff.Format(time.RFC3339))
			}
			opts.SchemaVersion = mark.SchemaVersion
			opts.MaxInvocationRowID = mark.MaxRowID
			if opts.MaxInvocationRowID == 0 {
				// The export saw an empty table: no invocation is covered.
				opts.MaxInvocationRowID = -1
			}
		}
	}

	s, err := openPruneStore(dbPath, pruneDryRun)
	if err != nil {
		return err
	}
	defer s.Close()
	ctx := cmd.Context()
	if report.SizeBefore, err = s.Size(ctx); err != nil {
		return err
	}
	if days > 0 {
		if report.Pruned, err = s.PruneResponses(ctx, opts); err != nil {
			if errors.Is(err, store.ErrRowsRenumbered) {
				return fmt.Errorf("the entity-use export mark no longer matches this database; run dp entity-use again, then dp prune: %w", err)
			}
			return err
		}
	}
	if pruneVacuum && !pruneDryRun {
		// Before, not after: a stop in between then leaves no mark, and the
		// next prune asks for a new export.
		if err := removeExportMark(dbPath); err != nil {
			return fmt.Errorf("not vacuumed: %w", err)
		}
		if err := s.Vacuum(ctx); err != nil {
			return err
		}
		report.Vacuumed = true
	}
	if report.SizeAfter, err = s.Size(ctx); err != nil {
		return err
	}
	if jsonOutput {
		return writePruneJSON(out, report)
	}
	printPruneReport(out, report)
	return nil
}

// pruneCutoff is the time days before now. It counts calendar days in UTC,
// which a time.Duration cannot hold past 106751 days, and refuses a cutoff
// that is not in the past: that would drop every response.
func pruneCutoff(now time.Time, days int) (time.Time, error) {
	if days >= 1 && days <= config.MaxResponseRetentionDays {
		if cutoff := now.UTC().AddDate(0, 0, -days); cutoff.Before(now) {
			return cutoff, nil
		}
	}
	return time.Time{}, fmt.Errorf("a retention of %d days gives no usable cutoff (no response text was dropped)", days)
}

// openPruneStore opens the store for a prune. A dry run opens it read-only:
// it neither creates a missing database nor migrates one.
func openPruneStore(path string, dryRun bool) (*store.SQLiteStore, error) {
	if !dryRun {
		s, err := store.New(path)
		if err != nil {
			return nil, fmt.Errorf("open store: %w", err)
		}
		return s, nil
	}
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no database at %s: a dry run does not create one", path)
		}
		return nil, fmt.Errorf("open store: %w", err)
	}
	s, err := store.NewReadOnly(path)
	if err != nil {
		return nil, fmt.Errorf("open store read-only for a dry run (run dp migrate first if the schema is old): %w", err)
	}
	return s, nil
}

func writePruneJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func printPruneReport(w io.Writer, r pruneReport) {
	verb := "Dropped"
	if r.DryRun {
		verb = "Would drop"
	}
	if r.Cutoff != nil {
		p := r.Pruned
		fmt.Fprintf(w, "%s response text recorded before %s (%d days): %d invocations, %d desires.\n",
			verb, r.Cutoff.Format(time.RFC3339), r.RetentionDays, p.Invocations, p.Desires)
		fmt.Fprintf(w, "Metadata of those rows: %d -> %d bytes (%d bytes of response text).\n",
			p.MetadataBytesBefore, p.MetadataBytesAfter, p.ResponseBytes)
	}
	fmt.Fprintf(w, "Database: %d bytes (%d free) -> %d bytes (%d free)", r.SizeBefore.Bytes, r.SizeBefore.FreeBytes, r.SizeAfter.Bytes, r.SizeAfter.FreeBytes)
	if r.Vacuumed {
		fmt.Fprintln(w, ", vacuumed.")
	} else {
		fmt.Fprintln(w, "; run with --vacuum to shrink the file.")
	}
}

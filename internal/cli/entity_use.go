package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/entityuse"
	"github.com/scbrown/desire-path/internal/legend"
	"github.com/scbrown/desire-path/internal/readuse"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var (
	entityUseJobs      string
	entityUseGazetteer string
	entityUseKinds     string
	entityUseUntil     string
)

var entityUseCmd = &cobra.Command{
	Use:   "entity-use",
	Short: "Export which Quipu entities each job read (ids and counts only)",
	Long: `entity-use runs the legend gazetteer and the work-item id rule over the stored
responses of successful Quipu reads, and prints one row per (seed, job,
entity): seed, job_id, attempt, entity, entity_type, how (always "read") and
count (the number of the job's read calls whose response named the entity).

It never prints response text, inputs or titles. The database is opened
read-only and read in short pages, so a running hook is never held up.

The export is off by default: set enabled = true in the [entity_use] table of
the config file. That table also says what a read is (read_tools,
write_tools, and the closed shell allowlist read_commands with its flags,
value_flags and read_paths), the work-item id pattern (item_pattern), how a
task names its item (task_prefixes) and the field paths of a job record
(job_record). With none of these set, no call is a read.

A row is joined to its job by the job_agent and job_task it was recorded
with. Only a row recorded without both of them is joined by --jobs: a
directory of job records (one JSON file per job), which is only read, maps
the row's session to a job; a job record never overrides recorded
attribution. A job needs a job id and a seed: a record or a row with an empty
one is not a job. Rows that join to no job are counted on stderr and not
exported. dp emits rows;
the table a consumer loads them into is the consumer's.

The gazetteer is the file 'dp legend-refresh' writes (DP_LEGEND_GAZETTEER);
its age is not checked here.

A finished export writes <db>.entity-use.json beside the database: the time
and the last invocation it read up to. dp prune drops response text only
from rows that mark covers, so run the export before the prune.`,
	Example: `  dp entity-use --jobs <job-record-dir>
  dp entity-use --jobs <job-record-dir> --kinds gazetteer --json`,
	SilenceUsage: true,
	RunE:         runEntityUse,
}

func init() {
	entityUseCmd.Flags().StringVar(&entityUseJobs, "jobs", "", "directory of job records for the session join")
	entityUseCmd.Flags().StringVar(&entityUseGazetteer, "gazetteer", "", "gazetteer path (default: the legend gazetteer)")
	entityUseCmd.Flags().StringVar(&entityUseKinds, "kinds", "", "extractors to run: gazetteer, item, or both (default: gazetteer, plus item when item_pattern is set)")
	entityUseCmd.Flags().StringVar(&entityUseUntil, "until", "", "only rows recorded before this RFC 3339 time")
	rootCmd.AddCommand(entityUseCmd)
}

func runEntityUse(cmd *cobra.Command, _ []string) error {
	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		return err
	}
	classifier, err := readuse.New(cfg.EntityUse)
	if err != nil {
		return err
	}
	if !classifier.Enabled {
		return fmt.Errorf("entity-use is off; set enabled = true in the [entity_use] table of %s", configPath)
	}
	kinds := entityUseKinds
	if kinds == "" {
		kinds = "gazetteer"
		if classifier.ItemPattern() != nil {
			kinds += ",item"
		}
	}
	gazetteer, items := false, false
	for _, k := range strings.Split(kinds, ",") {
		switch strings.TrimSpace(k) {
		case "gazetteer":
			gazetteer = true
		case "item":
			items = true
		default:
			return fmt.Errorf("unknown --kinds value %q (use gazetteer, item)", k)
		}
	}
	if items && classifier.ItemPattern() == nil {
		return fmt.Errorf("--kinds item needs item_pattern in the [entity_use] table")
	}
	var until time.Time
	if entityUseUntil != "" {
		var err error
		if until, err = time.Parse(time.RFC3339Nano, entityUseUntil); err != nil {
			return fmt.Errorf("--until: %w", err)
		}
	}
	var g *legend.Gazetteer
	if gazetteer {
		path := entityUseGazetteer
		if path == "" {
			path = legendGazetteerPath()
		}
		var err error
		if g, err = legend.Load(path, 0, time.Now()); err != nil {
			return fmt.Errorf("load gazetteer (run dp legend-refresh first): %w", err)
		}
	}
	jobs := map[string]entityuse.Job{}
	if entityUseJobs != "" {
		var err error
		if jobs, err = entityuse.LoadJobs(entityUseJobs, classifier); err != nil {
			return fmt.Errorf("read job records: %w", err)
		}
	}
	st, err := openReadOnlyStore()
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()
	local, ok := st.(*store.SQLiteStore)
	if !ok {
		return fmt.Errorf("entity-use reads a local database; it does not run against a remote store")
	}

	// The export mark is taken before the scan: every row recorded before
	// this moment, up to this rowid, is read below.
	started := time.Now().UTC()
	maxRowID, err := local.MaxInvocationRowID(cmd.Context())
	if err != nil {
		return err
	}
	mark := exportMark{Until: started, MaxRowID: maxRowID}
	if !until.IsZero() && until.Before(started) {
		mark.Until = until.UTC()
	}

	var reads, unjoined, joined int
	sessions := map[string]bool{}
	counter := entityuse.NewCounter()
	err = local.ScanReads(cmd.Context(), until, classifier.ReadTools(), classifier.Programs(), func(r store.ReadRow) error {
		var meta map[string]json.RawMessage
		if json.Unmarshal(r.Metadata, &meta) != nil || !entityuse.IsRead(classifier, r.ToolName, meta) {
			return nil
		}
		response, ok := meta["tool_response"]
		if !ok {
			return nil
		}
		reads++
		job, ok := entityuse.JobFromMetadata(meta, classifier)
		if !ok {
			job, ok = jobs[r.InstanceID]
		}
		if !ok {
			unjoined++
			return nil
		}
		joined++
		sessions[job.JobID] = true
		text := entityuse.ResponseText(response)
		var found []entityuse.Entity
		for _, e := range entityuse.Extract(g, classifier.ItemPattern(), text) {
			if e.Type == "item" && !items || e.Type != "item" && !gazetteer {
				continue
			}
			found = append(found, e)
		}
		counter.Add(job, found)
		return nil
	})
	if err != nil {
		return err
	}
	rows := counter.Rows()
	out := cmd.OutOrStdout()
	if jsonOutput {
		enc := json.NewEncoder(out)
		for _, r := range rows {
			if err := enc.Encode(r); err != nil {
				return err
			}
		}
	} else {
		fmt.Fprintln(out, strings.Join(entityuse.Columns, "\t"))
		for _, r := range rows {
			fmt.Fprintf(out, "%s\t%s\t%s\t%s\t%s\t%s\t%d\n", r.Seed, r.JobID, r.Attempt, r.Entity, r.EntityType, r.How, r.Count)
		}
	}
	var gz, it int
	seeds := map[string]bool{}
	jobsWithRows := map[string]bool{}
	for _, r := range rows {
		seeds[r.Seed] = true
		jobsWithRows[r.JobID] = true
		if r.EntityType == "item" {
			it++
		} else {
			gz++
		}
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "entity-use: %d Quipu reads with a stored response; %d joined to %d jobs, %d unjoined; %d rows (%d gazetteer, %d item) over %d jobs and %d seeds\n",
		reads, joined, len(sessions), unjoined, len(rows), gz, it, len(jobsWithRows), len(seeds))
	// Only a finished export moves the mark that lets dp prune drop text.
	if err := advanceExportMark(dbPath, mark); err != nil {
		return fmt.Errorf("export done, but dp prune will not see it: %w", err)
	}
	return nil
}

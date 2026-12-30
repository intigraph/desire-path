package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/ingest"
	"github.com/scbrown/desire-path/internal/metrics"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

var ingestSource string
var agyReceipt bool
var agyRecoveryKey string

var ingestCmd = &cobra.Command{
	Use:   "ingest",
	Short: "Ingest tool call data from a source plugin",
	Long: `Ingest reads raw tool call data from stdin, extracts structured fields
using the specified source plugin, and records the resulting invocation
to the database.

Each source plugin knows how to parse a specific AI tool's output format
(e.g., Claude Code, Cursor). The --source flag selects which plugin to use.

For normalized agy-completion-v1 input, --agy-receipt requires --source agy,
session_id, tool_use_id and an initialized local database. It emits only a
verified JSON receipt, even with --json. Duplicate calls, filtered calls and
unconfirmed writes exit nonzero without a receipt.
Add --agy-recovery-key on first delivery and retries to allow byte-identical
retries under unchanged policy. Use an owner-only regular file containing exactly
32 raw bytes. Legacy, withheld and redacted events cannot be recovered.

Use "dp ingest --source <name>" with data piped to stdin.`,
	Example: `  # Ingest a Claude Code tool call
  cat tool-call.json | dp ingest --source claude-code

  # Ingest a normalized agy completion
  dp ingest --source agy < completion.json

  # Confirm a normalized agy completion
  dp ingest --source agy --agy-receipt < completion.json

  dp ingest --source agy --agy-receipt --agy-recovery-key ~/.dp/receipt.key < completion.json

  # Ingest with JSON output
  echo '{"tool":"Read","input":{"path":"foo.txt"}}' | dp ingest --source claude-code --json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if cmd.Flags().Changed("agy-recovery-key") && (!agyReceipt || agyRecoveryKey == "") {
			return errAgyReceipt
		}
		if agyReceipt {
			if ingestSource != "agy" || len(args) != 0 {
				return errAgyReceipt
			}
			return runAgyReceipt(os.Stdin, cmd.OutOrStdout())
		}
		if ingestSource == "" {
			names := source.Names()
			if len(names) == 0 {
				return fmt.Errorf("--source flag is required (no sources registered)")
			}
			return fmt.Errorf("--source flag is required (available: %s)", strings.Join(names, ", "))
		}

		if source.Get(ingestSource) == nil {
			return fmt.Errorf("unknown source: %q", ingestSource)
		}

		return runIngestCommand(cmd.ErrOrStderr(), ingestSource, "Ingested")
	},
}

// runIngestCommand reads one tool call from stdin and records it. Run as a
// tool-call hook it has one total time limit, never creates or migrates the
// store, and the call passes whatever happens. verb names the record in the
// line printed for a call piped in by hand.
func runIngestCommand(stderr io.Writer, ingestSource, verb string) error {
	// A tool-call hook: one total time limit for the whole run, and the
	// call passes whatever happens. A payload piped in by hand (no hook
	// event name, or a terminal on stdin) keeps ordinary errors. Whether
	// the run is a hook is decided from the hook's own signal before the
	// limit starts; without one, the limit starts only once a hook
	// payload has been read.
	limit := hookTimeLimit()
	signalled := hookSignalled(ingestSource)
	return runHook(stderr, ingestSource, limit, signalled, func(h *hookRun) error {
		if ingestSource != "codex" && isTTY(os.Stdin) {
			h.notAHook()
		}
		inputLimit := int64(1 << 62)
		if ingestSource == "codex" {
			inputLimit = codexHookInputLimit
		}
		raw, err := readHookInput(os.Stdin, inputLimit)
		if err != nil {
			return err
		}
		if ingestSource != "codex" && !isHookPayload(raw) {
			h.notAHook()
		} else if !signalled {
			h.armNow()
		}
		if !h.passThrough.Load() && !jsonOutput && spoolOn() {
			if err := spoolCall(raw, ingestSource); err != nil {
				return err
			}
			h.markRecorded()
			return nil
		}
		if ingestSource == "codex" {
			fitCodexRolloutWait(h, limit)
		}
		inv, err := doIngestHook(h, raw, ingestSource, hookClockStart())
		if err != nil {
			return err
		}
		if inv == nil {
			return nil // filtered by allowlist
		}
		h.markRecorded()
		if jsonOutput {
			enc := json.NewEncoder(os.Stdout)
			if ingestSource != "codex" {
				enc.SetIndent("", "  ")
			}
			return enc.Encode(inv)
		}
		if ingestSource != "codex" {
			fmt.Fprintf(stderr, "%s invocation: %s (source: %s, tool: %s)\n", verb, inv.ID, inv.Source, inv.ToolName)
		}
		return nil
	})
}

// doIngest runs the ingest pipeline: read stdin, extract fields via source
// plugin, check track_tools allowlist, and persist the invocation. Returns
// nil invocation (and nil error) when the tool is filtered by the allowlist.
func doIngest(sourceName string) (*model.Invocation, error) {
	started := time.Now()
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil, fmt.Errorf("reading stdin: %w", err)
	}
	return doIngestRawSince(raw, sourceName, started)
}

// doIngestRaw is doIngest for a payload already read.
func doIngestRaw(raw []byte, sourceName string) (*model.Invocation, error) {
	return doIngestRawSince(raw, sourceName, time.Now())
}

func doIngestRawSince(raw []byte, sourceName string, started time.Time) (*model.Invocation, error) {
	return doIngestHook(nil, raw, sourceName, started)
}

// extractCall reads the fields of one call. They are nil when the call is not
// to be recorded because its tool is not on the track_tools allowlist.
func extractCall(raw []byte, sourceName string) (*source.Fields, error) {
	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		return extractTrackedCall(raw, sourceName, nil)
	}
	ingest.SetNoStore(cfg.NoStoreRule())
	return extractTrackedCall(raw, sourceName, cfg.TrackTools)
}

func extractTrackedCall(raw []byte, sourceName string, tools []string) (*source.Fields, error) {
	src := source.Get(sourceName)
	if src == nil {
		return nil, fmt.Errorf("unknown source: %q", sourceName)
	}
	fields, err := src.Extract(raw)
	if err != nil {
		return nil, missed(missPayloadInvalid, fmt.Errorf("extracting fields: %w", err))
	}

	if len(tools) > 0 && !slices.Contains(tools, fields.ToolName) {
		return nil, nil
	}
	return fields, nil
}

// ingestFields stores one call: extraction is done, the privacy steps and
// the write are ahead. A variable so a test can stall it.
var ingestFields = ingest.IngestFields

// doIngestHook is doIngestRawSince for a hook run h (nil when not a hook). It
// marks the run recorded as soon as the record is in the store, before the
// metrics push.
func doIngestHook(h *hookRun, raw []byte, sourceName string, started time.Time) (*model.Invocation, error) {
	fields, err := extractCall(raw, sourceName)
	if err != nil || fields == nil {
		return nil, err
	}

	var s store.Store
	if h != nil && !h.passThrough.Load() {
		s, err = openHookStore()
	} else if s, err = openStore(); err != nil {
		err = missed(missStoreUnavailable, fmt.Errorf("open store: %w", err))
	}
	if err != nil {
		return nil, err
	}
	defer s.Close()

	// The store is handed over as it is, never wrapped: ingest asks it whether
	// it is remote and whether it can fill in turns later.
	ctx := context.Background()
	if h != nil {
		ctx = ingest.OnInvocationStored(ctx, h.markInvocationStored)
	}
	inv, err := ingestFields(ctx, s, fields, sourceName)
	if err != nil {
		reportMetrics(s, sourceName, started, 1)
		return nil, err
	}
	if h != nil {
		h.markRecorded()
	}

	// FUNCTIONAL COUNTERS (aegis-lu5502). Pushed, because `dp ingest` runs once
	// per tool call and exits — there is nothing alive to scrape. What is pushed
	// is the STORE's own totals, not a per-run count: a Pushgateway replaces a
	// job's samples, so "I did 1 ingest" would sit at a flat 1 forever however
	// much work happened. Store totals move with the work, and they are the
	// numbers `dp stats` already reports. Never fatal — see internal/metrics.
	reportMetrics(s, sourceName, started, 0)

	return &inv, nil
}

// reportMetrics pushes the store's totals and this run's liveness. It swallows
// everything: an ingest must not fail because a metrics gateway is unreachable,
// unauthenticated or unconfigured.
func reportMetrics(s store.Store, sourceName string, started time.Time, status int) {
	var samples []metrics.Sample
	if status == 0 {
		st, err := s.Stats(context.Background())
		if err != nil {
			fmt.Fprintf(os.Stderr, "metrics: store totals unavailable (%v) — producer group still pushed\n", err)
			status = 0 // the INGEST succeeded; only the reading failed
		} else {
			// NO source label: store.Stats is an unfiltered COUNT over the whole
			// `desires` table, so these are GLOBAL totals. Labelling a global
			// number with whichever source happened to trigger the push made it
			// read as per-source AND destroyed the previous source's series on
			// every push (measured, aegis-lu5502). Per-source counts already
			// exist as st.TopSources if we ever want them.
			samples = []metrics.Sample{
				{Name: "desire_path_desires_total", Value: float64(st.TotalDesires)},
				{Name: "desire_path_unique_paths", Value: float64(st.UniquePaths)},
				{Name: "desire_path_desires_last_24h", Value: float64(st.Last24h)},
				{Name: "desire_path_desires_last_7d", Value: float64(st.Last7d)},
			}
		}
	}
	metrics.Report(os.Stderr, sourceName, samples, started, status)
}

func init() {
	ingestCmd.Flags().StringVar(&agyRecoveryKey, "agy-recovery-key", "", "owner-only key file for recoverable --agy-receipt deliveries")
	ingestCmd.Flags().BoolVar(&agyReceipt, "agy-receipt", false, "confirm local storage with an agy-completion-v1 JSON receipt")
	ingestCmd.Flags().StringVar(&ingestSource, "source", "", "source plugin name (required)")
	rootCmd.AddCommand(ingestCmd)
}

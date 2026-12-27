package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/scbrown/desire-path/internal/adoption"
	"github.com/scbrown/desire-path/internal/signpost"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/spf13/cobra"
)

var adoptionPhase, adoptionStart, adoptionEnd, adoptionLog string

var adoptionHookCmd = &cobra.Command{
	Use: "adoption-hook", Short: "Observe prospective payload path use (hook internal)",
	Long: `Observe exact PreToolUse/PostToolUse invocation IDs and file operations.
Enabled only by DP_SIGNPOST_ADOPTION_DIR, which must be a private absolute directory.
DP_SIGNPOST_ADOPTION_ROOTS names a JSON file mapping index repository names to local
checkouts. Missing repository identity is unknown, never zero adoption. Responses,
commands, transcripts, CWDs and raw paths are not stored in this collector.
This command emits no hook context and never changes tool results.`,
	Example: `  DP_SIGNPOST_ADOPTION_DIR=/private/experiment dp adoption-hook --phase pre < hook.json`,
	RunE:    runAdoptionHook,
}

var adoptionReportCmd = &cobra.Command{
	Use: "adoption-report", Short: "Report a fixed prospective adoption window",
	Long: `Report completed paired outcomes and unknown, pending and unpaired observations.
--start and --end must name the fixed observed-install evaluation window as RFC3339
timestamps. --payload-log checks coverage against the original signpost JSONL with
a tolerant parser and reports malformed lines. Rates cover completed paired rows
only; missing/censored rows and an undefined zero-base ratio are not a verdict.
Nothing automatically disables payload injection.`,
	Example: `  DP_SIGNPOST_ADOPTION_DIR=/private/experiment dp adoption-report --start 2026-01-01T00:00:00Z --end 2026-01-08T00:00:00Z --payload-log offers.jsonl --json`,
	RunE:    runAdoptionReport,
}

func init() {
	adoptionHookCmd.Flags().StringVar(&adoptionPhase, "phase", "", "pre or post")
	adoptionReportCmd.Flags().StringVar(&adoptionStart, "start", "", "observed installation time (RFC3339)")
	adoptionReportCmd.Flags().StringVar(&adoptionEnd, "end", "", "fixed window end (RFC3339)")
	adoptionReportCmd.Flags().StringVar(&adoptionLog, "payload-log", "", "original offer JSONL for coverage/malformed counts")
	rootCmd.AddCommand(adoptionHookCmd, adoptionReportCmd)
}

func openAdoption(ctx context.Context) (*adoption.Store, error) {
	s, err := adoption.Open(ctx, os.Getenv("DP_SIGNPOST_ADOPTION_DIR"), adoption.Resolver{Scope: os.Getenv("DP_SIGNPOST_REPO")})
	if err != nil {
		return nil, err
	}
	roots, err := adoption.LoadRoots(os.Getenv("DP_SIGNPOST_ADOPTION_ROOTS"))
	if err != nil {
		_ = s.Invalid(ctx, "")
		s.Close()
		return nil, err
	}
	s.Resolver.Roots = roots
	return s, nil
}

// codexHookInputLimit bounds a PostToolUse payload read whole: the tool's
// response arrives inside it and is recorded as the harness delivered it.
const codexHookInputLimit = 64 << 20

// adoptionInputLimit is the collector's own bound, kept as it was.
const adoptionInputLimit = (1 << 20) + 1

// runAdoptionHook is also where a Codex tool call is recorded. Codex already
// runs `dp adoption-hook --phase post` on PostToolUse for every tool, so
// recording here needs no new hook line, and a new line is what would put a
// hook-trust question in front of every Codex pane. Claude Code calls are
// recorded by their own ingest hook and are not recorded here.
func runAdoptionHook(cmd *cobra.Command, args []string) error {
	if adoptionPhase != "post" {
		return observeAdoption(cmd, func() ([]byte, error) {
			return io.ReadAll(io.LimitReader(os.Stdin, adoptionInputLimit))
		})
	}
	// The post phase is also Codex's per-call hook, so reading stdin, the
	// record and the collector share one total time limit, counted from the
	// start of the process whatever the environment says. The same line runs
	// under Claude Code too, so the run is told apart by its own payload:
	// once the payload names a transcript that is not a Codex rollout, or an
	// event other than PostToolUse, it is not a Codex call, and a limit that
	// runs out is never counted as a Codex miss. A payload that is not a
	// Codex tool call is the collector's alone and keeps its own results.
	limit := hookTimeLimit()
	return runHook(os.Stderr, "codex", limit, true, func(h *hookRun) error {
		raw, readErr := readCodexHookPayload(h, os.Stdin)
		collectorInput := func() ([]byte, error) {
			if len(raw) > adoptionInputLimit {
				return raw[:adoptionInputLimit], readErr
			}
			return raw, readErr
		}
		if readErr != nil || !source.IsCodexToolUse(raw) {
			h.notAHook()
			return observeAdoption(cmd, collectorInput)
		}
		h.otherHarness.Store(false)
		recordErr := recordCodexToolUse(h, limit, raw)
		if h.recorded.Load() && os.Getenv("DP_SIGNPOST_ADOPTION_DIR") != "" {
			h.markAdopting()
		}
		// A collector problem is reported, never an exit status that could
		// hold the turn, and never counted as a missed record.
		if err := observeAdoption(cmd, collectorInput); err != nil {
			fmt.Fprintf(os.Stderr, "dp: adoption observation: %v\n", err)
		}
		return recordErr
	})
}

// readCodexHookPayload reads the whole hook payload from r (up to
// codexHookInputLimit) and, while it arrives, marks the run as another
// harness's as soon as a top-level transcript_path or hook_event_name shows
// that it cannot be a Codex tool call.
func readCodexHookPayload(h *hookRun, r io.Reader) ([]byte, error) {
	var buf bytes.Buffer
	tee := io.TeeReader(io.LimitReader(r, codexHookInputLimit), &buf)
	scanTopLevelHookFields(json.NewDecoder(tee), func(key, value string) {
		switch {
		case key == "transcript_path" && !strings.HasPrefix(filepath.Base(value), "rollout-"),
			key == "hook_event_name" && value != "PostToolUse":
			h.otherHarness.Store(true)
		}
	})
	_, err := io.Copy(io.Discard, tee)
	return buf.Bytes(), err
}

// scanTopLevelHookFields walks the top-level object of a JSON stream and calls
// found for each string-valued transcript_path or hook_event_name. It stops
// at the first token it cannot read, or once both are seen; the caller reads
// the rest.
func scanTopLevelHookFields(dec *json.Decoder, found func(key, value string)) {
	seen := 0
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		key, _ := tok.(string)
		if key == "transcript_path" || key == "hook_event_name" {
			v, err := dec.Token()
			if err != nil {
				return
			}
			if str, ok := v.(string); ok {
				found(key, str)
				if seen++; seen == 2 {
					return
				}
				continue
			}
			if d, ok := v.(json.Delim); ok && (d == '{' || d == '[') {
				return
			}
			continue
		}
		var skip json.RawMessage
		if dec.Decode(&skip) != nil {
			return
		}
	}
}

func observeAdoption(cmd *cobra.Command, input func() ([]byte, error)) (result error) {
	defer func() {
		if result != nil && os.Getenv("DP_SIGNPOST_ADOPTION_DIR") != "" {
			if adoption.MarkGap(os.Getenv("DP_SIGNPOST_ADOPTION_DIR")) != nil {
				fmt.Fprintln(os.Stderr, "adoption gap marker unavailable; collection cannot support a verdict")
			}
		}
	}()
	if os.Getenv("DP_SIGNPOST_ADOPTION_DIR") == "" {
		return nil
	}
	if adoptionPhase != "pre" && adoptionPhase != "post" {
		return errors.New("phase must be pre or post")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 100*time.Millisecond)
	defer cancel()
	s, err := openAdoption(ctx)
	if err != nil {
		return errors.New("adoption observer unavailable; coverage is unknown")
	}
	defer s.Close()
	raw, err := input()
	if err != nil {
		_ = s.Invalid(ctx, "")
		return errors.New("adoption input unavailable; coverage is unknown")
	}
	h, err := adoption.Parse(raw)
	if err != nil {
		_ = s.Invalid(ctx, h.Session)
		return errors.New("adoption input invalid; coverage is unknown")
	}
	if h.Event != "" && ((adoptionPhase == "pre" && h.Event != "PreToolUse") || (adoptionPhase == "post" && h.Event != "PostToolUse" && h.Event != "PostToolUseFailure")) {
		_ = s.Invalid(ctx, h.Session)
		return errors.New("adoption hook phase mismatch")
	}
	if adoptionPhase == "pre" {
		err = s.Start(ctx, h)
	} else {
		err = s.Finish(ctx, h)
	}
	if err != nil {
		return errors.New("adoption observation dropped; coverage is unknown")
	}
	return nil
}

func publishAdoption(ctx context.Context, raw []byte, event signpost.Event) {
	dropped := true
	defer func() {
		if dropped && os.Getenv("DP_SIGNPOST_ADOPTION_DIR") != "" {
			if adoption.MarkGap(os.Getenv("DP_SIGNPOST_ADOPTION_DIR")) != nil {
				fmt.Fprintln(os.Stderr, "adoption gap marker unavailable; collection cannot support a verdict")
			}
		}
	}()
	if os.Getenv("DP_SIGNPOST_ADOPTION_DIR") == "" {
		return
	}
	s, err := openAdoption(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adoption offer observation dropped; coverage is unknown")
		return
	}
	defer s.Close()
	h, err := adoption.Parse(raw)
	if err != nil {
		_ = s.Invalid(ctx, h.Session)
		fmt.Fprintln(os.Stderr, "adoption offer context invalid; coverage is unknown")
		return
	}
	refs := make([]adoption.Reference, 0, len(event.PayloadRefs))
	for _, hit := range event.PayloadRefs {
		refs = append(refs, adoption.Reference{Repo: hit.Repo, Path: hit.Path})
	}
	if s.Publish(ctx, h, event.EventID, event.Timestamp, refs) != nil {
		fmt.Fprintln(os.Stderr, "adoption offer observation dropped; coverage is unknown")
		return
	}
	dropped = false
}

func runAdoptionReport(cmd *cobra.Command, _ []string) error {
	if os.Getenv("DP_SIGNPOST_ADOPTION_DIR") == "" {
		return errors.New("collector is not enabled")
	}
	start, err := time.Parse(time.RFC3339Nano, adoptionStart)
	if err != nil {
		return errors.New("start must be an observed-install RFC3339 timestamp")
	}
	end, err := time.Parse(time.RFC3339Nano, adoptionEnd)
	if err != nil || !end.After(start) {
		return errors.New("end must be a later RFC3339 timestamp")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), 5*time.Second)
	defer cancel()
	s, err := openAdoption(ctx)
	if err != nil {
		return err
	}
	defer s.Close()
	summary, err := s.Summary(ctx, start, end)
	if err != nil {
		return errors.New("collector report unavailable")
	}
	result := map[string]any{"start": start, "end": end, "window_elapsed": !time.Now().Before(end), "summary": summary,
		"measure":     "same-session explicit path operation in next ten started tool calls",
		"rates_scope": "completed paired observations only; not a verdict on unknown/censored rows"}
	if adoptionLog != "" {
		coverage, err := s.Coverage(ctx, adoptionLog, start, end)
		if err != nil {
			return err
		}
		result["coverage"] = coverage
	}
	enc := json.NewEncoder(cmd.OutOrStdout())
	enc.SetIndent("", "  ")
	return enc.Encode(result)
}

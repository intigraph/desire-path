package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/ingest"
	"github.com/scbrown/desire-path/internal/redact"
	"github.com/scbrown/desire-path/internal/store"
)

var errAgyReceipt = errors.New("agy completion storage unconfirmed")

type completionReceipt struct {
	Payload  string `json:"payload"`
	Source   string `json:"source"`
	Session  string `json:"session_id"`
	Call     string `json:"tool_use_id"`
	Outcome  string `json:"outcome"`
	Recorded bool   `json:"recorded"`
}

// Keep stdout on the caller side of the hook deadline. An abandoned writer
// or a fail-open hook exit cannot produce a receipt.
func runAgyReceipt(in io.Reader, out io.Writer) error {
	cfg, err := config.LoadFrom(configPath)
	if err != nil || (storeMode != "" && storeMode != "local") || (cfg.StoreMode != "" && cfg.StoreMode != "local") {
		return errAgyReceipt
	}
	path := dbPath
	if cfg.DBPath != "" && !rootCmd.PersistentFlags().Changed("db") {
		path = cfg.DBPath
	}
	configureReadUse(cfg)
	confirmed := make(chan completionReceipt, 1)
	err = runHook(io.Discard, "agy", hookTimeLimit(), true, func(h *hookRun) error {
		const limit = 64 << 20
		raw, err := readHookInput(in, limit+1)
		if err != nil || len(raw) > limit {
			return errAgyReceipt
		}
		receipt, err := recordAgyCompletion(h, raw, cfg, path)
		if err != nil {
			return err
		}
		h.markRecorded()
		confirmed <- receipt
		return nil
	})
	if err != nil {
		return errAgyReceipt
	}
	select {
	case receipt := <-confirmed:
		if err := json.NewEncoder(out).Encode(receipt); err != nil {
			return errAgyReceipt
		}
		return nil
	default:
		return errAgyReceipt
	}
}

// Require exact, unique envelope keys. The ordinary extractor accepts aliases
// and encoding/json otherwise silently combines repeated fields.
func completionObject(raw []byte, allowed ...string) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errAgyReceipt
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || !slices.Contains(allowed, key) || fields[key] != nil {
			return nil, errAgyReceipt
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, errAgyReceipt
		}
		fields[key] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, errAgyReceipt
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errAgyReceipt
	}
	return fields, nil
}

func recordAgyCompletion(h *hookRun, raw []byte, cfg *config.Config, path string) (completionReceipt, error) {
	var empty completionReceipt
	obj, err := completionObject(raw, "session_id", "tool_use_id", "tool_name", "tool_input", "cwd", "tool_response", "hook_event_name")
	if err != nil || !utf8.Valid(raw) {
		return empty, errAgyReceipt
	}
	response, err := completionObject(obj["tool_response"], "error")
	if err != nil {
		return empty, errAgyReceipt
	}
	fields, err := extractTrackedCall(raw, "agy", cfg.TrackTools)
	if err != nil || fields == nil {
		return empty, errAgyReceipt
	}
	var call, message, event string
	if json.Unmarshal(obj["tool_use_id"], &call) != nil ||
		json.Unmarshal(obj["hook_event_name"], &event) != nil ||
		json.Unmarshal(response["error"], &message) != nil {
		return empty, errAgyReceipt
	}
	for _, id := range []string{fields.InstanceID, call} {
		if _, n := redact.Text(id); n != 0 || strings.TrimSpace(id) == "" {
			return empty, errAgyReceipt
		}
	}
	failed := strings.TrimSpace(message) != ""
	if failed != (event == "PostToolUseFailure") {
		return empty, errAgyReceipt
	}
	outcome := "success"
	if failed {
		outcome = "failure"
	}
	key, err := json.Marshal([]string{"agy-completion-v1", fields.InstanceID, call})
	if err != nil {
		return empty, err
	}
	ctx := ingest.WithUniqueCall(context.Background(), string(key), time.Now())
	if agyRecoveryKey != "" {
		receipt := completionReceipt{"agy-completion-v1", "agy", fields.InstanceID, call, outcome, true}
		if err := recoverableCompletion(ctx, raw, cfg, path, fields, receipt); err != nil {
			return empty, err
		}
		return receipt, nil
	}
	s, err := store.NewCurrent(path)
	if err != nil {
		return empty, err
	}
	defer s.Close()
	ctx = ingest.OnInvocationStored(ctx, h.markInvocationStored)
	inv, err := ingest.IngestFieldsWithNoStore(ctx, s, fields, "agy", cfg.NoStoreRule())
	if err != nil {
		return empty, err
	}
	var metadata struct {
		Call string `json:"tool_use_id"`
	}
	if inv.Source != "agy" || inv.InstanceID != fields.InstanceID || inv.IsError != failed ||
		json.Unmarshal(inv.Metadata, &metadata) != nil || metadata.Call != call {
		return empty, errAgyReceipt
	}
	if err := s.ConfirmInvocation(ctx, inv); err != nil {
		return empty, err
	}
	return completionReceipt{"agy-completion-v1", "agy", inv.InstanceID, metadata.Call, outcome, true}, nil
}

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/ingest"
	"github.com/scbrown/desire-path/internal/redact"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

func receiptKey(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errAgyReceipt
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errAgyReceipt
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || (opened.Mode() != 0600 && opened.Mode() != 0400) || opened.Size() != 32 {
		return nil, errAgyReceipt
	}
	key, err := io.ReadAll(io.LimitReader(f, 33))
	if err != nil || len(key) != 32 {
		return nil, errAgyReceipt
	}
	return key, nil
}

// The envelope parser has already checked syntax and EOF. Walk all nested
// objects before decoding into maps, including objects inside arrays.
func unambiguousValue(d *json.Decoder) bool {
	tok, err := d.Token()
	if err != nil {
		return false
	}
	switch v := tok.(type) {
	case string:
		return !strings.ContainsRune(v, utf8.RuneError) && !strings.Contains(v, redact.Marker) && !strings.Contains(v, "error text withheld (no-store tool)")
	case json.Delim:
		seen := map[string]bool{}
		for d.More() {
			if v == '{' {
				k, err := d.Token()
				name, ok := k.(string)
				if err != nil || !ok || seen[name] || strings.ContainsRune(name, utf8.RuneError) {
					return false
				}
				seen[name] = true
			}
			if !unambiguousValue(d) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	return true
}

func recoverableCompletion(ctx context.Context, raw []byte, cfg *config.Config, path string, fields *source.Fields, r completionReceipt) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	rule := cfg.NoStoreRule()
	if rule.Match(r.Source, fields.ToolName) != "" || !unambiguousValue(d) {
		return errAgyReceipt
	}
	if _, n, ok := redact.JSON(raw); !ok || n != 0 {
		return errAgyReceipt
	}
	if _, n, ok := redact.InputJSON(fields.ToolInput); !ok || n != 0 {
		return errAgyReceipt
	}
	key, err := receiptKey(agyRecoveryKey)
	if err != nil {
		return err
	}
	defer clear(key)
	policy, err := json.Marshal([]any{cfg, os.Getenv("DP_QUIPU_REVIEW"), os.Getenv("DP_QUIPU_HTTP_HOSTS"), os.Getenv("QUIPU_SERVER"), os.Getenv("DP_AGENT")})
	if err != nil {
		return err
	}
	c := store.AgyCompletion{Version: r.Payload, Source: r.Source, Session: r.Session, Call: r.Call, Outcome: r.Outcome, Policy: policy}
	return ingest.CompleteAgy(ctx, path, key, raw, c, fields, rule)
}

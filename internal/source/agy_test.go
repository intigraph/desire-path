package source

import (
	"strings"
	"testing"
)

func TestAgyExtract(t *testing.T) {
	src := Get("agy")
	if src == nil || src.Name() != "agy" {
		t.Fatal("missing agy source")
	}
	for _, tc := range []struct {
		name, event, response, want string
		invalid                     bool
	}{
		{"success", "PostToolUse", `{"error":""}`, "", false},
		{"nested error", "PostToolUse", `{"error":"denied"}`, "denied", false},
		{"failure", "PostToolUseFailure", `{"error":"failed"}`, "failed", false},
		{"empty failure", "PostToolUseFailure", `{"error":""}`, "PostToolUseFailure", false},
		{"wrong event", "PreToolUse", `{"error":""}`, "", true},
		{"missing error", "PostToolUse", `{}`, "", true},
		{"null", "PostToolUse", `null`, "", true},
		{"wrong shape", "PostToolUse", `"private"`, "", true},
		{"bad error", "PostToolUseFailure", `{"error":{"private":1}}`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"hook_event_name":"` + tc.event + `","tool_name":"Read","tool_input":{},"call_id":"c","session_id":"s","tool_response":` + tc.response + `}`
			f, err := src.Extract([]byte(raw))
			if tc.invalid {
				if err == nil || strings.Contains(err.Error(), "private") {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err != nil || f.Error != tc.want || f.InstanceID != "s" || string(f.Extra["tool_use_id"]) != `"c"` {
				t.Fatalf("fields=%+v err=%v", f, err)
			}
		})
	}
}

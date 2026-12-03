package ingest

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
)

func TestSuccessfulArgumentDesire(t *testing.T) {
	for _, command := range []string{"st inbox -d x -", "st inbox -d x --file -", "st agent spawn --read pr"} {
		t.Run(command, func(t *testing.T) {
			t.Setenv("DP_AGENT", "test-agent")
			input, _ := json.Marshal(map[string]string{"command": command})
			fields := &source.Fields{ToolName: "Bash", ToolInput: input, Extra: map[string]json.RawMessage{"tool_response": json.RawMessage(`{"stdout":"delivered","exit_code":0}`)}}
			s := &fakeStore{}
			inv, err := IngestFields(context.Background(), s, fields, "claude-code")
			if err != nil {
				t.Fatal(err)
			}
			if inv.IsError || inv.Error != "" {
				t.Fatalf("successful invocation changed: %+v", inv)
			}
			if len(s.desires) != 1 || s.desires[0].Category != model.CategoryArgumentDesire {
				t.Fatalf("desires=%+v", s.desires)
			}
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(inv.Metadata, &meta); err != nil {
				t.Fatal(err)
			}
			if len(meta["argument_desires"]) == 0 || string(meta["agent"]) != `"test-agent"` {
				t.Fatalf("metadata=%s", inv.Metadata)
			}
			if fields.Error != "" || len(fields.Extra) != 1 {
				t.Fatal("mutated caller")
			}
		})
	}
}

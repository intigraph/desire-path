package analyze

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
)

func shapeInput(command string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"command": command})
	return b
}

func TestArgumentShapes(t *testing.T) {
	for _, tt := range []struct {
		command, shape, rule string
		known                bool
	}{
		{"st inbox -d alice -", "st inbox -d <agent> -", "st-inbox-stdin", true},
		{"st inbox -d 'alice' '-'", "st inbox -d <agent> -", "st-inbox-stdin", true},
		{"st inbox -d bob --file -", "st inbox -d <agent> --file -", "st-inbox-file-stdin", true},
		{"st inbox -d bob --file=-", "st inbox -d <agent> --file -", "st-inbox-file-stdin", true},
		{"st agent spawn --read pr", "st agent spawn --read pr", "st-spawn-pr-binding", true},
		{"dp paths --since 7d", "dp paths --since <duration>", "dp-paths-relative-since", true},
		{"dp list --since 24h", "dp list --since <duration>", "dp-list-relative-since", true},
		{"st inbox -d secret-agent secret-message", "st inbox -d <agent> <arg>", "", true},
		{"st inbox -d x - < private-file", "st inbox -d <agent> -", "st-inbox-stdin", true},
		{"$CMD inbox -d x -", "", "", false},
		{"bash -c 'st inbox -d x -'", "", "", false},
		{"st inbox 'unterminated", "", "", false},
	} {
		t.Run(tt.command, func(t *testing.T) {
			shapes, observations, known := ArgumentShapes(shapeInput(tt.command))
			if known != tt.known {
				t.Fatalf("known=%v", known)
			}
			if !known {
				return
			}
			if len(shapes) != 1 || shapes[0] != tt.shape {
				t.Fatalf("shapes=%v", shapes)
			}
			found := false
			for _, o := range observations {
				if o.Rule == tt.rule {
					found = true
				}
			}
			if tt.rule != "" && !found || tt.rule == "" && len(observations) > 0 {
				t.Fatalf("observations=%v", observations)
			}
		})
	}
}

func TestAggregateCommandShapes(t *testing.T) {
	now := time.Now()
	desires := []model.Desire{}
	// Distinct agents, repeated sessions, pipeline and repeated shape in one call.
	for i, command := range []string{"st inbox -d alice -", "echo private | st inbox -d bob -", "st inbox -d charlie -; st inbox -d charlie -"} {
		metadata := json.RawMessage(`{"agent":"a"}`)
		if i == 1 {
			metadata = json.RawMessage(`{"agent":"b"}`)
		}
		if i == 2 {
			metadata = nil
		}
		desires = append(desires, model.Desire{ToolName: "Bash", ToolInput: shapeInput(command), Metadata: metadata, SessionID: "one-session", Timestamp: now.Add(time.Duration(i) * time.Minute)})
	}
	desires = append(desires, model.Desire{ToolName: "Bash", ToolInput: shapeInput("$CMD x")})
	report := AggregateCommandShapes(desires)
	first := report.Shapes[0]
	if first.Shape != "st inbox -d <agent> -" || first.Count != 3 || first.Agents != 2 || first.MissingAgents != 1 || report.Unknown != 1 {
		t.Fatalf("report=%+v first=%+v", report, first)
	}
	encoded, _ := json.Marshal(report)
	for _, secret := range []string{"alice", "bob", "charlie", "private", "one-session"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
}

func TestInboxReplayCounts(t *testing.T) {
	desires := make([]model.Desire, 54)
	for i := range desires {
		command := "st inbox -d agent ordinary-message"
		if i < 19 {
			command = "st inbox -d agent -"
		}
		desires[i] = model.Desire{ToolName: "Bash", ToolInput: shapeInput(command)}
	}
	report := AggregateCommandShapes(desires)
	if len(report.Shapes) != 2 {
		t.Fatalf("report=%+v", report)
	}
	if report.Shapes[1].Shape != "st inbox -d <agent> -" || report.Shapes[1].Count != 19 {
		t.Fatalf("report=%+v", report)
	}
	// A suspected semantic mismatch is not a failed invocation.
	desires = desires[:1]
	desires[0].Category = model.CategoryArgumentDesire
	families := AggregateFailureFamilies(desires, time.Hour, time.Now())
	if len(families.Families) != 0 || families.ExcludedByReason["argument_desire"] != 1 {
		t.Fatalf("families=%+v", families)
	}
}

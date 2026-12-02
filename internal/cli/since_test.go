package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/scbrown/desire-path/internal/analyze"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/store"
	"testing"
	"time"
)

func TestParseSinceAt(t *testing.T) {
	now := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	for _, tt := range []struct {
		input string
		want  time.Time
		bad   bool
	}{
		{"7d", now.Add(-7 * 24 * time.Hour), false},
		{"24h", now.Add(-24 * time.Hour), false},
		{"30m", now.Add(-30 * time.Minute), false},
		{"2026-12-01T00:00:00Z", now.Add(-24 * time.Hour), false},
		{"-7d", time.Time{}, true}, {"0d", time.Time{}, true},
		{"9223372036854775807d", time.Time{}, true}, {"0s", time.Time{}, true},
		{"", time.Time{}, true}, {"tomorrow", time.Time{}, true},
	} {
		t.Run(tt.input, func(t *testing.T) {
			got, err := parseSinceAt(tt.input, now)
			if (err != nil) != tt.bad {
				t.Fatalf("error=%v", err)
			}
			if !tt.bad && !got.Equal(tt.want) {
				t.Fatalf("got=%v want=%v", got, tt.want)
			}
		})
	}
}

func TestPathsAndListRelativeSince(t *testing.T) {
	db := t.TempDir() + "/desires.db"
	s, err := store.New(db)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for i, age := range []time.Duration{time.Hour, 8 * 24 * time.Hour} {
		d := model.Desire{ID: fmt.Sprint(i), ToolName: "Bash", Timestamp: now.Add(-age), Error: "failure", ToolInput: json.RawMessage(`{"command":"st inbox -d x -"}`)}
		if err := s.RecordDesire(context.Background(), d); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	// Cobra keeps global flag variables between tests; preserve their state.
	oldPathsSince, oldListSince, oldTurns := pathsSince, listSince, pathsTurns
	oldListSource, oldListTool, oldListCategory, oldListLimit := listSource, listTool, listCategory, listLimit
	oldDB, oldJSON := dbPath, jsonOutput
	t.Cleanup(func() {
		pathsSince, listSince, pathsTurns = oldPathsSince, oldListSince, oldTurns
		listSource, listTool, listCategory, listLimit = oldListSource, oldListTool, oldListCategory, oldListLimit
		dbPath, jsonOutput = oldDB, oldJSON
	})
	for _, command := range []string{"paths", "list", "command-shapes"} {
		t.Run(command, func(t *testing.T) {
			listSource, listTool, listCategory = "", "", ""
			rootCmd.SetArgs([]string{command, "--db", db, "--since", "7d", "--json"})
			var runErr error
			output := captureStdout(t, func() { runErr = rootCmd.Execute() })
			if runErr != nil {
				t.Fatal(runErr)
			}
			if command == "command-shapes" {
				var report analyze.ShapeReport
				if err := json.Unmarshal([]byte(output), &report); err != nil {
					t.Fatal(err)
				}
				if len(report.Shapes) != 1 || report.Shapes[0].Count != 1 {
					t.Fatalf("report=%+v", report)
				}
			} else {
				var rows []map[string]any
				if err := json.Unmarshal([]byte(output), &rows); err != nil {
					t.Fatal(err)
				}
				if len(rows) != 1 {
					t.Fatalf("output=%s", output)
				}
			}
		})
	}
}

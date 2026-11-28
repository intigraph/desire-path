package source

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/scbrown/desire-path/internal/model"
)

// feedback accepts explicit capability feedback through the existing ingest
// pipeline and SQLite store. It performs no command execution or access change.
type feedback struct{}

func init()                           { Register(&feedback{}) }
func (*feedback) Name() string        { return "feedback" }
func (*feedback) Description() string { return "Explicit categorized capability feedback" }
func (*feedback) Extract(raw []byte) (*Fields, error) {
	var f Fields
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("feedback: parsing JSON: %w", err)
	}
	if strings.TrimSpace(f.ToolName) == "" {
		return nil, fmt.Errorf("feedback: tool_name is required")
	}
	if !model.ValidDesireCategory(f.Category) {
		return nil, fmt.Errorf("feedback: unknown desire category: %q", f.Category)
	}
	if f.Category == model.CategoryRejectedCall && strings.TrimSpace(f.Error) == "" {
		return nil, fmt.Errorf("feedback: rejected-call requires a rejection reason in error")
	}
	return &f, nil
}

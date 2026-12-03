package ingest

import (
	"encoding/json"
	"os"

	"github.com/scbrown/desire-path/internal/analyze"
	"github.com/scbrown/desire-path/internal/source"
)

func argumentEvidence(fields *source.Fields) (*source.Fields, []analyze.ArgumentObservation) {
	switch fields.ToolName {
	case "Bash", "exec_command", "functions.exec_command":
	default:
		return fields, nil
	}
	shapes, observations, known := analyze.ArgumentShapes(fields.ToolInput)
	f := *fields
	f.Extra = make(map[string]json.RawMessage, len(fields.Extra)+3)
	for k, v := range fields.Extra {
		f.Extra[k] = v
	}
	if agent := os.Getenv("DP_AGENT"); agent != "" {
		f.Extra["agent"], _ = json.Marshal(agent)
	} // declared, not authenticated
	if known {
		// Shapes describe submitted intent, not which compound member failed.
		f.Extra["command_shapes"], _ = json.Marshal(shapes)
	}
	if known && len(observations) > 0 {
		f.Extra["argument_desires"], _ = json.Marshal(observations)
	}
	return &f, observations
}

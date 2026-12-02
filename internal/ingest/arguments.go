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
	_, observations, known := analyze.ArgumentShapes(fields.ToolInput)
	f := *fields
	f.Extra = make(map[string]json.RawMessage, len(fields.Extra)+2)
	for k, v := range fields.Extra {
		f.Extra[k] = v
	}
	if agent := os.Getenv("DP_AGENT"); agent != "" {
		f.Extra["agent"], _ = json.Marshal(agent)
	} // declared, not authenticated
	if known && len(observations) > 0 {
		f.Extra["argument_desires"], _ = json.Marshal(observations)
	}
	return &f, observations
}

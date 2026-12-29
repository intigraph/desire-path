package source

import (
	"cmp"
	"encoding/json"
	"errors"
	"strings"
)

type agySource struct{}

func init() { Register(agySource{}) }

func (agySource) Name() string { return "agy" }
func (agySource) Description() string {
	return "Normalized agy PostToolUse and PostToolUseFailure hooks"
}

func (agySource) Extract(raw []byte) (*Fields, error) {
	// Only carry normalized call fields forward. The prompt and transcript
	// belong to the conversation and are unnecessary for classifying the call.
	var hook struct {
		Event     string          `json:"hook_event_name"`
		Session   string          `json:"session_id"`
		CWD       string          `json:"cwd"`
		Tool      string          `json:"tool_name"`
		Input     json.RawMessage `json:"tool_input"`
		ToolUseID string          `json:"tool_use_id"`
		CallID    string          `json:"call_id"`
		Response  struct {
			Error *string `json:"error"`
		} `json:"tool_response"`
	}
	if err := json.Unmarshal(raw, &hook); err != nil {
		return nil, errors.New("agy: invalid hook payload")
	}
	if hook.Event != "PostToolUse" && hook.Event != "PostToolUseFailure" {
		return nil, errors.New("agy: expected PostToolUse or PostToolUseFailure")
	}
	if strings.TrimSpace(hook.Tool) == "" || len(hook.Input) == 0 || hook.Input[0] != '{' {
		return nil, errors.New("agy: expected tool_name and tool_input object")
	}
	if hook.Response.Error == nil {
		return nil, errors.New("agy: expected tool_response.error string")
	}
	message := strings.TrimSpace(*hook.Response.Error)
	if hook.Event == "PostToolUseFailure" && message == "" {
		message = "PostToolUseFailure"
	}
	f := &Fields{
		ToolName: hook.Tool, InstanceID: hook.Session, CWD: hook.CWD,
		ToolInput: hook.Input, Error: message,
		Extra: map[string]json.RawMessage{"tool_input": hook.Input},
	}
	f.Extra["hook_event_name"], _ = json.Marshal(hook.Event) // strings always marshal
	if hook.ToolUseID != "" && hook.CallID != "" && hook.ToolUseID != hook.CallID {
		return nil, errors.New("agy: conflicting call identifiers")
	}
	if id := cmp.Or(hook.ToolUseID, hook.CallID); id != "" {
		f.Extra["tool_use_id"], _ = json.Marshal(id) // strings always marshal
	}
	return f, nil
}

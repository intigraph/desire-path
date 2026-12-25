package source

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Codex has no PostToolUseFailure event: PostToolUse fires for every
// completed call, failed or not, and its payload does not say which. A shell
// call's tool_response is only the command's output text. The outcome is read
// from the payload where it carries one, and otherwise from the call's
// item_completed record in the rollout (transcript_path), whose item.id is the
// hook's tool_use_id. Codex writes that record while the hook runs, so the
// lookup waits a short, bounded time for it.

// CodexRolloutWait bounds how long a PostToolUse extraction waits for the
// call's record to appear in the rollout. Variable for tests.
var CodexRolloutWait = time.Second

// codexRolloutTail is how much of the end of a rollout is searched. A call's
// record is written next to the hook, so it is near the end.
const codexRolloutTail = 4 << 20

var codexExitHeader = regexp.MustCompile(`\AExit code: (-?[0-9]+)\b`)

// privateContentMarkers name tools whose responses carry a person's mail,
// calendar, documents or browsing. Their response text is never stored; the
// call itself (name, session, outcome) still is.
//
// A marker is matched against each word of the tool name (see
// toolNameParts), not against the whole name, so a marker inside an
// unrelated word does not hide a tool. Edge markers hide a word that starts
// or ends with them: "mail" hides gmail, hotmail, protonmail and mailbox,
// "drive" hides googledrive and onedrive, "docs" hides gdocs. Inner markers
// hide a word that contains them anywhere: calendars, browserbase,
// googlecalendar. Trailing digits are ignored, so gmail2 is mail too.
var (
	privateEdgeMarkers  = []string{"mail", "mails", "drive", "drives", "docs", "gcal"}
	privateInnerMarkers = []string{"calendar", "browser", "chrome", "playwright", "computeruse"}
	// ordinaryWords start or end with an edge marker but name no private
	// content: a mail server's config linter, a hardware driver, a docstring.
	ordinaryWords = map[string]bool{
		"mailer": true, "mailers": true, "driver": true, "drivers": true,
		"docstring": true, "docstrings": true,
	}
)

// PrivateContentTool reports whether a tool's response must not be stored.
func PrivateContentTool(toolName string) bool {
	words := toolNameParts(toolName)
	for i, word := range words {
		if privateWord(word) {
			return true
		}
		if word == "computer" && i+1 < len(words) && words[i+1] == "use" {
			return true
		}
	}
	return false
}

func privateWord(word string) bool {
	word = strings.TrimRightFunc(word, unicode.IsDigit)
	if word == "" || ordinaryWords[word] {
		return false
	}
	for _, m := range privateEdgeMarkers {
		if strings.HasPrefix(word, m) || strings.HasSuffix(word, m) {
			return true
		}
	}
	for _, m := range privateInnerMarkers {
		if strings.Contains(word, m) {
			return true
		}
	}
	return false
}

// toolNameParts splits a tool name into lower-case words at every character
// that is not a letter or digit, and returns each such run both whole and
// split again at each lower-to-upper case change, so mcp__google_drive__read,
// claude-in-chrome, sendMail and PlayWright all yield a matching word.
func toolNameParts(name string) []string {
	var words []string
	var run, cur []rune
	runStart := 0
	flushCur := func() {
		if len(cur) > 0 {
			words = append(words, strings.ToLower(string(cur)))
			cur = cur[:0]
		}
	}
	flushRun := func() {
		flushCur()
		if len(words)-runStart > 1 {
			words = append(words, strings.ToLower(string(run)))
		}
		run = run[:0]
		runStart = len(words)
	}
	prevLower := false
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if unicode.IsUpper(r) && prevLower {
				flushCur()
			}
			cur = append(cur, r)
			run = append(run, r)
			prevLower = unicode.IsLower(r) || unicode.IsDigit(r)
		default:
			flushRun()
			prevLower = false
		}
	}
	flushRun()
	return words
}

// knownCodexToolUseFields map to universal Fields; the rest goes into Extra.
var knownCodexToolUseFields = map[string]bool{
	"tool_name": true, "session_id": true, "tool_input": true, "cwd": true, "error": true,
}

// IsCodexToolUse reports whether raw is a Codex PostToolUse hook payload. A
// Codex payload names its rollout as transcript_path; Claude Code's
// transcript is not a rollout file, so the same hook command can serve both
// harnesses without recording a Claude call twice.
func IsCodexToolUse(raw []byte) bool {
	var m struct {
		Event      string `json:"hook_event_name"`
		Transcript string `json:"transcript_path"`
		TurnID     string `json:"turn_id"`
	}
	if json.Unmarshal(raw, &m) != nil || m.Event != "PostToolUse" {
		return false
	}
	return strings.HasPrefix(filepath.Base(m.Transcript), "rollout-") && m.TurnID != ""
}

func extractCodexToolUse(m map[string]json.RawMessage) (*Fields, error) {
	f := &Fields{Extra: map[string]json.RawMessage{}}
	if err := json.Unmarshal(m["tool_name"], &f.ToolName); err != nil || f.ToolName == "" {
		return nil, fmt.Errorf("codex: PostToolUse missing required field: tool_name")
	}
	if v, ok := m["session_id"]; ok {
		if err := json.Unmarshal(v, &f.InstanceID); err != nil {
			return nil, fmt.Errorf("codex: parsing session_id: %w", err)
		}
	}
	if v, ok := m["cwd"]; ok {
		if err := json.Unmarshal(v, &f.CWD); err != nil {
			return nil, fmt.Errorf("codex: parsing cwd: %w", err)
		}
	}
	if v, ok := m["tool_input"]; ok && string(v) != "null" {
		f.ToolInput = v
	}
	for k, v := range m {
		if !knownCodexToolUseFields[k] {
			f.Extra[k] = v
		}
	}

	private := PrivateContentTool(f.ToolName)
	response := m["tool_response"]
	outcome := "unknown"
	if v, ok := m["error"]; ok && string(v) != "null" {
		var text string
		if json.Unmarshal(v, &text) == nil && text != "" {
			f.Error, outcome = text, "payload-error"
		}
	}
	if outcome == "unknown" {
		var errText string
		errText, outcome = codexResponseOutcome(response, private)
		f.Error = errText
	}
	if outcome == "unknown" {
		path := extraString(f.Extra, "transcript_path")
		id := extraString(f.Extra, "tool_use_id")
		if status, code, found := codexRolloutOutcome(path, id, CodexRolloutWait); found {
			outcome = "rollout"
			if code != nil {
				f.Extra["exit_code"], _ = json.Marshal(*code)
			}
			switch {
			case code != nil && *code != 0:
				f.Error = fmt.Sprintf("exit code %d", *code)
			case status == "failed" || status == "declined":
				f.Error = "tool call " + status
			}
		}
	}
	f.Extra["outcome_source"], _ = json.Marshal(outcome)

	if private && response != nil {
		delete(f.Extra, "tool_response")
		f.Extra["tool_response_withheld"] = json.RawMessage(`"private-content tool"`)
	}
	return f, nil
}

// codexResponseOutcome reads an outcome the response itself carries: an MCP
// result's isError, or the "Exit code: N" header apply_patch output starts
// with. A plain shell output string carries none.
func codexResponseOutcome(response json.RawMessage, private bool) (string, string) {
	if len(response) == 0 {
		return "", "unknown"
	}
	var text string
	if json.Unmarshal(response, &text) == nil {
		if match := codexExitHeader.FindStringSubmatch(text); match != nil {
			if code, err := strconv.Atoi(match[1]); err == nil && code != 0 {
				return fmt.Sprintf("exit code %d", code), "response-exit-code"
			}
			return "", "response-exit-code"
		}
		return "", "unknown"
	}
	var mcp struct {
		IsError *bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(response, &mcp) != nil || mcp.IsError == nil {
		return "", "unknown"
	}
	if !*mcp.IsError {
		return "", "mcp-isError"
	}
	msg := "MCP tool reported isError"
	if !private {
		for _, c := range mcp.Content {
			if c.Type == "text" && strings.TrimSpace(c.Text) != "" {
				msg = strings.TrimSpace(c.Text)
				break
			}
		}
		msg = truncateUTF8(msg, codexErrorLimit)
	}
	return msg, "mcp-isError"
}

// codexErrorLimit bounds the MCP error text kept as a call's error, in bytes.
const codexErrorLimit = 500

// truncateUTF8 cuts s to at most limit bytes without splitting a rune.
func truncateUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// codexRolloutOutcome finds the item_completed record whose item.id is id,
// polling until wait elapses. It never fails loudly: an unreadable rollout or
// a record that does not appear in time is simply not found.
func codexRolloutOutcome(path, id string, wait time.Duration) (status string, code *int, found bool) {
	if path == "" || id == "" {
		return "", nil, false
	}
	needle := []byte(`"id":"` + id + `"`)
	deadline := time.Now().Add(wait)
	var offset int64 = -1
	for {
		status, code, found, offset = scanRollout(path, needle, offset)
		if found || !time.Now().Before(deadline) {
			return status, code, found
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// scanRollout searches complete lines from offset (or the tail, when offset
// is negative) and returns where the next scan should start.
func scanRollout(path string, needle []byte, offset int64) (string, *int, bool, int64) {
	file, err := os.Open(path)
	if err != nil {
		return "", nil, false, offset
	}
	defer file.Close()
	if offset < 0 {
		if info, err := file.Stat(); err == nil && info.Size() > codexRolloutTail {
			offset = info.Size() - codexRolloutTail
		} else {
			offset = 0
		}
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", nil, false, offset
	}
	reader := bufio.NewReaderSize(file, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if err != nil {
			return "", nil, false, offset // a partial last line is read again next time
		}
		offset += int64(len(line))
		if !bytes.Contains(line, needle) || !bytes.Contains(line, []byte(`"item_completed"`)) {
			continue
		}
		var rec struct {
			Payload struct {
				Type string `json:"type"`
				Item struct {
					ID       string `json:"id"`
					Status   string `json:"status"`
					ExitCode *int   `json:"exit_code"`
				} `json:"item"`
			} `json:"payload"`
		}
		if json.Unmarshal(line, &rec) != nil || rec.Payload.Type != "item_completed" {
			continue
		}
		if `"id":"`+rec.Payload.Item.ID+`"` == string(needle) {
			return rec.Payload.Item.Status, rec.Payload.Item.ExitCode, true, offset
		}
	}
}

func extraString(extra map[string]json.RawMessage, key string) string {
	var s string
	if json.Unmarshal(extra[key], &s) != nil {
		return ""
	}
	return s
}

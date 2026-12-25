package source

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"
)

// These payloads are Codex CLI 0.163 PostToolUse hook payloads captured from a
// synthetic session, with paths and identifiers replaced.

const codexSession = "01a2aab0-0000-7000-8000-000000000001"
const codexTurn = "01a2aab0-0000-7000-8000-0000000000aa"

func codexPayload(t *testing.T, rollout, tool, id, input, response string) []byte {
	t.Helper()
	return []byte(`{"session_id":"` + codexSession + `","turn_id":"` + codexTurn + `",` +
		`"transcript_path":` + quote(rollout) + `,"cwd":"/work/repo","hook_event_name":"PostToolUse",` +
		`"model":"gpt-test","permission_mode":"bypassPermissions","tool_name":"` + tool + `",` +
		`"tool_input":` + input + `,"tool_response":` + response + `,"tool_use_id":"` + id + `"}`)
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// rolloutItem is one item_completed record as Codex writes it.
func rolloutItem(id, itemType, status string, exit string) string {
	extra := ""
	if exit != "" {
		extra = `,"exit_code":` + exit
	}
	return `{"timestamp":"2026-12-25T00:54:38.953Z","ordinal":13,"type":"event_msg","payload":{"type":"item_completed",` +
		`"thread_id":"` + codexSession + `","turn_id":"` + codexTurn + `","item":{"type":"` + itemType + `","id":"` + id + `",` +
		`"command":["/bin/zsh","-lc","x"],"status":"` + status + `","aggregated_output":""` + extra + `}}}` + "\n"
}

func writeRollout(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout-2026-12-24T19-53-16-"+codexSession+".jsonl")
	head := `{"timestamp":"2026-12-25T00:53:16Z","type":"session_meta","payload":{"id":"` + codexSession + `"}}` + "\n"
	if err := os.WriteFile(path, []byte(head+strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func extractCodex(t *testing.T, raw []byte) *Fields {
	t.Helper()
	f, err := (&codexCLI{}).Extract(raw)
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	return f
}

func TestCodexPostToolUseRecordsRealToolName(t *testing.T) {
	id := "exec-e5e2a6a7-0000-4000-8000-000000000001"
	rollout := writeRollout(t, rolloutItem(id, "CommandExecution", "completed", "0"))
	raw := codexPayload(t, rollout, "Bash", id, `{"command":"echo hello-dp"}`, `"hello-dp\n"`)
	if !IsCodexToolUse(raw) {
		t.Fatal("a Codex PostToolUse payload was not recognised")
	}
	f := extractCodex(t, raw)
	if f.ToolName != "Bash" || f.InstanceID != codexSession || f.CWD != "/work/repo" {
		t.Fatalf("fields = %+v", f)
	}
	if f.Error != "" {
		t.Fatalf("Error = %q, want success", f.Error)
	}
	if string(f.ToolInput) != `{"command":"echo hello-dp"}` {
		t.Fatalf("ToolInput = %s", f.ToolInput)
	}
	for key, want := range map[string]string{
		"transcript_path": quote(rollout), "tool_use_id": quote(id), "turn_id": quote(codexTurn),
		"tool_response": `"hello-dp\n"`, "outcome_source": `"rollout"`, "exit_code": "0",
	} {
		if got := string(f.Extra[key]); got != want {
			t.Errorf("Extra[%s] = %s, want %s", key, got, want)
		}
	}
}

func TestCodexFailedShellCallIsAnErrorFromTheRollout(t *testing.T) {
	id := "exec-c30685e1-0000-4000-8000-000000000002"
	rollout := writeRollout(t, rolloutItem(id, "CommandExecution", "failed", "1"))
	raw := codexPayload(t, rollout, "Bash", id, `{"command":"ls /nonexistent-dp-probe"}`,
		`"ls: /nonexistent-dp-probe: No such file or directory\n"`)
	f := extractCodex(t, raw)
	if f.Error != "exit code 1" {
		t.Fatalf("Error = %q, want exit code 1", f.Error)
	}
}

// Codex writes the call's record while the hook runs, so it may appear after
// the extraction starts.
func TestCodexRolloutRecordWrittenDuringTheHookIsFound(t *testing.T) {
	id := "exec-1095ffab-0000-4000-8000-000000000003"
	rollout := writeRollout(t)
	go func() {
		time.Sleep(80 * time.Millisecond)
		f, _ := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0)
		f.WriteString(rolloutItem(id, "CommandExecution", "failed", "1"))
		f.Close()
	}()
	f := extractCodex(t, codexPayload(t, rollout, "Bash", id, `{"command":"false"}`, `""`))
	if f.Error != "exit code 1" {
		t.Fatalf("Error = %q, want exit code 1", f.Error)
	}
}

func TestCodexMissingRolloutRecordIsUnknownNotFailure(t *testing.T) {
	old := CodexRolloutWait
	CodexRolloutWait = 50 * time.Millisecond
	defer func() { CodexRolloutWait = old }()
	rollout := writeRollout(t)
	f := extractCodex(t, codexPayload(t, rollout, "Bash", "exec-absent", `{"command":"true"}`, `""`))
	if f.Error != "" || string(f.Extra["outcome_source"]) != `"unknown"` {
		t.Fatalf("Error = %q outcome = %s", f.Error, f.Extra["outcome_source"])
	}
}

func TestCodexApplyPatchExitHeader(t *testing.T) {
	rollout := writeRollout(t)
	ok := extractCodex(t, codexPayload(t, rollout, "apply_patch", "exec-p1",
		`{"command":"*** Begin Patch\n*** Add File: note.txt\n+probe.\n*** End Patch"}`,
		`"Exit code: 0\nWall time: 0 seconds\nOutput:\nSuccess. Updated the following files:\nA note.txt\n"`))
	if ok.Error != "" || string(ok.Extra["outcome_source"]) != `"response-exit-code"` {
		t.Fatalf("success: Error = %q outcome = %s", ok.Error, ok.Extra["outcome_source"])
	}
	bad := extractCodex(t, codexPayload(t, rollout, "apply_patch", "exec-p2", `{"command":"x"}`,
		`"Exit code: 1\nWall time: 0 seconds\nOutput:\nverification failed\n"`))
	if bad.Error != "exit code 1" {
		t.Fatalf("failure: Error = %q", bad.Error)
	}
}

func TestCodexMCPCallKeepsItsNameAndIsError(t *testing.T) {
	rollout := writeRollout(t)
	ok := extractCodex(t, codexPayload(t, rollout, "mcp__node_repl__js", "exec-m1", `{"code":"1+1","title":"Evaluating expression"}`,
		`{"content":[{"type":"text","text":"2"}],"isError":false,"_meta":{"codex/nodeReplExecutionDurationMs":0}}`))
	if ok.ToolName != "mcp__node_repl__js" || ok.Error != "" {
		t.Fatalf("success: %+v", ok)
	}
	bad := extractCodex(t, codexPayload(t, rollout, "mcp__homelab__quipu_query", "exec-m2", `{"sparql":"SELECT 1"}`,
		`{"content":[{"type":"text","text":"query timed out"}],"isError":true}`))
	if bad.ToolName != "mcp__homelab__quipu_query" || bad.Error != "query timed out" {
		t.Fatalf("failure: name %q error %q", bad.ToolName, bad.Error)
	}
	if string(bad.Extra["tool_response"]) == "" {
		t.Fatal("an ordinary MCP response should be kept")
	}
}

func TestCodexPrivateContentToolResponsesAreNotStored(t *testing.T) {
	rollout := writeRollout(t)
	for _, tool := range []string{
		"mcp__codex_apps__gmail_search_emails", "mcp__google_calendar__list_events",
		"mcp__google_drive__read_file_content", "mcp__playwright__browser_snapshot",
		"mcp__chrome__get_page_text", "mcp__computer_use__screenshot",
	} {
		f := extractCodex(t, codexPayload(t, rollout, tool, "exec-x", `{"q":"x"}`,
			`{"content":[{"type":"text","text":"PRIVATE BODY"}],"isError":true}`))
		if _, ok := f.Extra["tool_response"]; ok {
			t.Errorf("%s: response stored", tool)
		}
		if strings.Contains(f.Error, "PRIVATE") {
			t.Errorf("%s: response text leaked into the error: %q", tool, f.Error)
		}
		if f.Error == "" || f.ToolName != tool {
			t.Errorf("%s: the call itself must still be recorded as failed: %+v", tool, f)
		}
		all, _ := json.Marshal(f)
		if strings.Contains(string(all), "PRIVATE") {
			t.Errorf("%s: private text in fields: %s", tool, all)
		}
	}
	if PrivateContentTool("Bash") || PrivateContentTool("mcp__homelab__quipu_search") || PrivateContentTool("apply_patch") {
		t.Fatal("ordinary tools must keep their responses")
	}
}

func TestClaudePostToolUseIsNotACodexCall(t *testing.T) {
	claude := []byte(`{"session_id":"s","transcript_path":"/home/a/.claude/projects/p/0b1c.jsonl","hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{},"tool_response":{},"tool_use_id":"toolu_1"}`)
	if IsCodexToolUse(claude) {
		t.Fatal("a Claude Code payload would be recorded twice")
	}
	if IsCodexToolUse([]byte(`{not json`)) {
		t.Fatal("malformed input recognised")
	}
}

func TestCodexOtherHookEventsStillRefused(t *testing.T) {
	_, err := (&codexCLI{}).Extract([]byte(`{"hook_event_name":"PreToolUse","session_id":"s","tool_name":"Bash"}`))
	if err == nil {
		t.Fatal("PreToolUse accepted")
	}
}

func TestCodexMCPErrorTextIsCutOnARuneBoundary(t *testing.T) {
	rollout := writeRollout(t)
	// 499 ASCII bytes and then a three-byte rune straddle the 500-byte limit.
	text := strings.Repeat("a", 499) + "€" + strings.Repeat("b", 50)
	f := extractCodex(t, codexPayload(t, rollout, "mcp__homelab__quipu_query", "exec-u1", `{}`,
		`{"content":[{"type":"text","text":`+quote(text)+`}],"isError":true}`))
	if !utf8.ValidString(f.Error) {
		t.Fatalf("error text is not valid UTF-8: %q", f.Error[len(f.Error)-3:])
	}
	if f.Error != strings.Repeat("a", 499) {
		t.Fatalf("error text = %d bytes, want the 499 bytes before the rune", len(f.Error))
	}
}

func TestPrivateContentToolFailsClosed(t *testing.T) {
	for _, tool := range []string{
		"mcp__codex_apps__gmail_search_emails", "mcp__claude_ai_Gmail__search_threads",
		"mcp__mail__send", "send_email", "sendMail", "mcp__google_calendar__list_events",
		"mcp__gcal__events", "mcp__google_drive__read_file_content", "GoogleDrive",
		"mcp__claude_ai_Claude_Docs__read", "google-docs", "mcp__playwright__browser_snapshot",
		"mcp__Claude_Browser__click", "mcp__claude-in-chrome__read_page", "mcp__chrome__get_page_text",
		"mcp__computer_use__screenshot", "computer-use", "computeruse",
		// A marker inside an ordinary word still hides the tool: only an
		// exact allow-listed name is exempt.
		"mcp__lint__docstring_check", "mcp__hw__list_drivers", "mcp__build__screwdriver",
		"mcp__repo__mailer_config_lint", "mcp__x__dockerdocsite", "Docstring_Check",
		"docstring_check2", "list_drivers_all", "my_screwdriver",
		// Separators split inside a marker do not hide it.
		"ma_il", "G-Drive", "play.wright", "computer__use",
	} {
		if !PrivateContentTool(tool) {
			t.Errorf("%s: a private-content tool must be withheld", tool)
		}
	}
	for _, tool := range []string{
		"Bash", "apply_patch", "mcp__homelab__quipu_search", "mcp__term__chromatic",
		"mcp__x__computers", "docstring_check", "list_drivers", "screwdriver",
	} {
		if PrivateContentTool(tool) {
			t.Errorf("%s: an ordinary tool must keep its response", tool)
		}
	}
}

// oldPrivateContentTool is the substring rule PrivateContentTool replaced,
// kept here so the new rule can be checked against every name it hid.
func oldPrivateContentTool(toolName string) bool {
	name := strings.ToLower(toolName)
	for _, marker := range []string{
		"mail", "calendar", "gcal", "drive", "docs", "browser", "chrome",
		"playwright", "computer_use", "computer-use", "computeruse",
	} {
		if strings.Contains(name, marker) {
			return true
		}
	}
	return false
}

// realToolNames are tool names from this repository's tests and fixtures, the
// harnesses' own mail, calendar, drive and browser tools, and compound names
// the substring rule hid: run-together, plural, numbered and other providers.
var realToolNames = []string{
	"Bash", "Read", "Edit", "Write", "WebFetch", "apply_patch", "shell",
	"mcp__acme__fetch", "mcp__acme_crm__get", "mcp__bobbin__read_chunk", "mcp__custom__ReadFile",
	"mcp__example__quipu_query", "mcp__forgejo__get_me", "mcp__lifegraph__query",
	"mcp__memory__search", "mcp__node_repl__js", "mcp__postgres__query",
	"mcp__homelab__quipu_search", "mcp__homelab__quipu_query",
	"mcp__quipu__quipu_query", "mcp__quipu__quipu_import_promote", "mcp__claude_ai_quipu__ask",
	"mcp__x__computers", "mcp__term__chromatic",
	"mcp__chrome__get_page_text", "mcp__claude_ai_Claude_Docs__read",
	"mcp__claude_ai_Gmail__get_thread", "mcp__claude_ai_Gmail__search_threads",
	"mcp__claude_ai_Google_Calendar__get_event", "mcp__claude_ai_Google_Calendar__list_events",
	"mcp__claude_ai_Google_Drive__read_file_content", "mcp__claude_ai_Google_Drive__search_files",
	"mcp__Claude_Browser__click", "mcp__claude-in-chrome__get_page_text",
	"mcp__claude-in-chrome__read_page", "mcp__codex_apps__gmail_search_emails",
	"mcp__computer_use__screenshot", "mcp__gcal__events", "mcp__google_calendar__list_events",
	"mcp__google_drive__read", "mcp__google_drive__read_file_content", "mcp__mail__send",
	"mcp__playwright__browser_snapshot", "mcp__synthetic_mail__get_thread",
	"send_email", "sendMail", "GoogleDrive", "google-docs", "computer-use", "computeruse",
	"mcp__browserbase__browserbase_session_create", "browserbase_session_create", "BrowserBase",
	"mcp__protonmail__read", "mcp__hotmail__list", "mcp__fastmail__search", "ProtonMail_send",
	"mcp__x__list_calendars", "mcp__gmail2__search", "mcp__googledrive__list",
	"mcp__googlecalendar__events", "googledocs_read", "mcp__onedrive__get", "mcp__gdrive__read",
	"mcp__gdocs__get", "mcp__webmail__inbox", "get_mailbox", "mcp__icalendar__parse",
	"PlayWright_click", "mcp__headlessbrowser__open", "mcp__chromedriver__run",
	"mcp__x__get_emails", "mcp__x__mail_merge", "mcp__x__gcalendar_list",
	"mcp__lint__docstring_check", "mcp__hw__list_drivers", "mcp__build__screwdriver",
	"mcp__repo__mailer_config_lint", "mcp__x__dockerdocsite",
}

// The new rule must hide every name the substring rule hid, in the fixtures
// and in the reviewer's examples, and keep every name it kept, except the
// exact allow-listed names (none of which the fixtures use under that name).
func TestPrivateContentToolHidesEveryNameTheSubstringRuleHid(t *testing.T) {
	hits := 0
	for _, tool := range append(append([]string(nil), realToolNames...), reviewerLeaks...) {
		if !oldPrivateContentTool(tool) {
			if PrivateContentTool(tool) {
				t.Errorf("%s: hidden, though the substring rule kept it", tool)
			}
			continue
		}
		hits++
		if !PrivateContentTool(tool) {
			t.Errorf("%s: the substring rule hid it, and it must stay hidden", tool)
		}
	}
	if hits < 60 {
		t.Fatalf("only %d names were hidden by the substring rule: the table lost its private names", hits)
	}
}

// For any name built from a marker with any prefix and suffix, any case and
// any separators or digits around and inside it, the tool is hidden unless
// its whole name is on the allow-list.
func TestPrivateContentToolPropertyMarkerAlwaysHides(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, uint64(time.Now().UnixNano())))
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_-.: /"
	const seps = "_-.: /__"
	randText := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		return string(b)
	}
	randCase := func(s string) string {
		b := []byte(s)
		for i := range b {
			if rng.IntN(2) == 0 {
				b[i] = byte(unicode.ToUpper(rune(b[i])))
			}
		}
		return string(b)
	}
	markers := []string{
		"mail", "calendar", "gcal", "drive", "docs", "browser", "chrome",
		"playwright", "computer_use", "computer-use", "computeruse",
	}
	for i := 0; i < 20000; i++ {
		marker := randCase(markers[rng.IntN(len(markers))])
		// Separators may also fall inside the marker.
		var m strings.Builder
		for j, r := range marker {
			if j > 0 && rng.IntN(6) == 0 {
				m.WriteByte(seps[rng.IntN(len(seps))])
			}
			m.WriteRune(r)
		}
		name := randText(rng.IntN(12)) + m.String() + randText(rng.IntN(12))
		if got, want := PrivateContentTool(name), !safeToolNames[name]; got != want {
			t.Fatalf("PrivateContentTool(%q) = %v, want %v", name, got, want)
		}
	}
	for name := range safeToolNames {
		if PrivateContentTool(name) {
			t.Errorf("%s: an allow-listed name must keep its response", name)
		}
		if !oldPrivateContentTool(name) {
			t.Errorf("%s: allow-listed, but it contains no marker", name)
		}
	}
}

// reviewerLeaks are names a marker hides only when it is matched anywhere in
// the name, not at the edge of one word.
var reviewerLeaks = []string{
	"mcp__gmailapi__send", "mcp__onedriveclient__get", "mcp__googledriveapi__list",
	"mcp__mymailbox__list", "mcp__gmail2go__x", "GMAILSearch", "GDOCSReader",
	"ONEDRIVEClient", "mcp__mailer__inbox", "dockerdocsite",
}

func TestPrivateContentToolHidesMarkersInsideWords(t *testing.T) {
	for _, tool := range reviewerLeaks {
		if !PrivateContentTool(tool) {
			t.Errorf("%s: a marker inside a word must still hide the tool", tool)
		}
	}
}

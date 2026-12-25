package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every credential below is synthetic: made-up values in the right shape.

// pem assembles a synthetic private key block so that no literal key header
// appears in source.
func pem(kind, body string) string {
	dash := strings.Repeat("-", 5)
	label := kind + "PRIVATE" + " KEY"
	return dash + "BEGIN " + label + dash + "\n" + body + "\n" + dash + "END " + label + dash
}

func TestTextRedactsCredentialShapes(t *testing.T) {
	cases := []struct {
		name, in, secret, keep string
	}{
		{"auth header", `curl -H "Authorization: Bearer fakeTOKENvalue123456"`, "fakeTOKENvalue123456", "Authorization: "},
		{"bare bearer", "token was bearer abcdefghij0123456789 then", "abcdefghij0123456789", "bearer "},
		{"token header", `curl -H "Token: fakeTKN012345" x`, "fakeTKN012345", "Token: "},
		{"token header lower", "token:fakeTKN012345", "fakeTKN012345", "token:"},
		{"token header scheme", "Token: Token fakeTKN012345", "fakeTKN012345", "Token: "},
		{"token header glued", "curl -HToken:fakeTKN012345 x", "fakeTKN012345", "-HToken:"},
		{"auth token scheme", `curl -H 'Authorization: Token fakeTKN012345'`, "fakeTKN012345", "Authorization: "},
		{"api key header", "X-Api-Key: synthetic-key-000111", "synthetic-key-000111", "X-Api-Key: "},
		{"curl user", "curl -u alice:notarealpw https://example.test", "notarealpw", "-u "},
		{"query token", "https://example.test/x?access_token=FAKE0123456789&q=1", "FAKE0123456789", "&q=1"},
		{"password assign", "login password=hunter2fake ok", "hunter2fake", "password="},
		{"password json", `{"user":"a","password": "Fake-Pass-99"}`, "Fake-Pass-99", `"user":"a"`},
		{"url userinfo", "postgres://app:fakesecret42@db.example.test/x", "fakesecret42", "@db.example.test"},
		{"aws key id", "key AKIAABCDEFGHIJKLMNOP here", "AKIAABCDEFGHIJKLMNOP", "key "},
		{"github token", "ghp_" + strings.Repeat("a1", 18), "ghp_" + strings.Repeat("a1", 18), ""},
		{"slack token", "xoxb-1234567890-fakefakefake", "xoxb-1234567890-fakefakefake", ""},
		{"sk key", "export KEY=sk-ant-" + strings.Repeat("x", 30), strings.Repeat("x", 30), "export KEY="},
		{"google key", "AIza" + strings.Repeat("B", 35), "AIza" + strings.Repeat("B", 35), ""},
		{"jwt", "eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.c2lnbmF0dXJlZmFrZQ", "c2lnbmF0dXJlZmFrZQ", ""},
		{"pem block", "x\n" + pem("RSA ", "MIIfakefakefake") + "\ny", "MIIfakefakefake", "x\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, n := Text(tc.in)
			if n == 0 || strings.Contains(out, tc.secret) {
				t.Fatalf("secret survived (n=%d): %q", n, out)
			}
			if !strings.Contains(out, Marker) {
				t.Fatalf("no marker in %q", out)
			}
			if tc.keep != "" && !strings.Contains(out, tc.keep) {
				t.Fatalf("lost surrounding text %q: %q", tc.keep, out)
			}
		})
	}
}

func TestTextLeavesOrdinaryTextAlone(t *testing.T) {
	for _, in := range []string{
		"ordinary output: 3 files changed, 12 insertions",
		"the token count was 1200 and the key was the cache key",
		"see https://example.test/docs?page=2",
		"input_tokens: 512",
		"max_tokens: 4096",
		"X-Token-Count 3",
	} {
		if out, n := Text(in); n != 0 || out != in {
			t.Errorf("changed ordinary text %q -> %q", in, out)
		}
	}
}

func TestTextIsIdempotent(t *testing.T) {
	once, _ := Text("password=fakepw Authorization: Bearer fakefakefake123")
	twice, n := Text(once)
	if twice != once || n != 0 {
		t.Fatalf("second pass changed text (n=%d): %q -> %q", n, once, twice)
	}
}

func TestJSONRedactsNestedStringsAndSecretKeys(t *testing.T) {
	raw := json.RawMessage(`{"content":[{"type":"text","text":"Authorization: Bearer fakeTOKEN0123456789"}],"client_secret":"zzfake","usage":{"input_tokens":42},"n":1.50}`)
	out, n, ok := JSON(raw)
	if !ok || n != 2 {
		t.Fatalf("ok=%v n=%d out=%s", ok, n, out)
	}
	s := string(out)
	if strings.Contains(s, "fakeTOKEN0123456789") || strings.Contains(s, "zzfake") {
		t.Fatalf("secret survived: %s", s)
	}
	if !strings.Contains(s, `"input_tokens":42`) || !strings.Contains(s, `1.50`) {
		t.Fatalf("non-secret values changed: %s", s)
	}
}

func TestJSONUnchangedBytesWhenClean(t *testing.T) {
	raw := json.RawMessage(`{ "b": 1,  "a": "x" }`)
	out, n, ok := JSON(raw)
	if !ok || n != 0 || string(out) != string(raw) {
		t.Fatalf("clean JSON rewritten: %s", out)
	}
	if _, _, ok := JSON(json.RawMessage(`not json`)); ok {
		t.Fatal("invalid JSON reported ok")
	}
}

func TestNoStoreDefaultsAndConfig(t *testing.T) {
	def := DefaultNoStoreRule()
	for _, tool := range []string{
		"mcp__claude_ai_Gmail__get_thread",
		"mcp__claude_ai_Google_Calendar__list_events",
		"mcp__claude_ai_Google_Drive__read_file_content",
		"mcp__playwright__browser_snapshot",
		"mcp__claude-in-chrome__get_page_text",
		"mcp__lifegraph__query",
	} {
		if def.Match("claude-code", tool) == "" {
			t.Errorf("default rule does not withhold %s", tool)
		}
	}
	for _, tool := range []string{"Bash", "Read", "mcp__quipu__quipu_query", "Grep"} {
		if p := def.Match("claude-code", tool); p != "" {
			t.Errorf("default rule withholds %s via %q", tool, p)
		}
	}

	custom := NewNoStore(false, []string{"mcp__acme__*", " source:cursor ", ""})
	if custom.Match("claude-code", "mcp__claude_ai_Gmail__get_thread") != "" {
		t.Error("defaults applied though disabled")
	}
	if custom.Match("claude-code", "MCP__Acme__Fetch") != "mcp__acme__*" {
		t.Error("custom tool pattern not matched case-insensitively")
	}
	if custom.Match("cursor", "Read") != "source:cursor" {
		t.Error("source pattern not matched")
	}
	if (NoStore{}).Match("claude-code", "anything") != "" {
		t.Error("zero rule matched")
	}
}

// -u and --user mean a credential only for curl or when the value has the
// user:password shape. Other programs' flags must reach the store unchanged.
func TestUserFlagOutsideCurlIsLeftAlone(t *testing.T) {
	for _, in := range []string{
		"git push -u origin main",
		"sort -u names.txt",
		"python -u train.py",
		"ps -u builder",
		"wget --user-agent 'Mozilla/5.0 (X11; Linux)' https://example.test",
		"curl --user-agent 'Mozilla/5.0 (X11; Linux)' https://example.test",
		"curl -s https://example.test/x; sort -u names.txt",
		"curl -s https://example.test/x | sort -u",
		"curl-config --libs -u",
		"git push -u origin main && curl -s https://example.test",
	} {
		if out, n := Text(in); n != 0 || out != in {
			t.Errorf("changed %q -> %q", in, out)
		}
	}
}

func TestUserFlagCredentials(t *testing.T) {
	for _, tc := range []struct{ in, secret, keep string }{
		{"curl -u alice:fakepw1 https://example.test", "fakepw1", "https://example.test"},
		{"curl --user alice:fakepw2 https://example.test", "fakepw2", "https://example.test"},
		{"curl --user=alice:fakepw3 https://example.test", "fakepw3", "https://example.test"},
		{"curl -u 'alice:fake pw4' https://example.test", "fake pw4", "https://example.test"},
		{"curl -s -u fakeonlyuser5 https://example.test", "fakeonlyuser5", "curl -s -u "},
		{"wget -u alice:fakepw6 https://example.test", "fakepw6", "wget -u "},
		{"git push -u origin main && curl -u bob:fakepw7 https://example.test", "fakepw7", "git push -u origin main"},
		{`{"command":"curl -u carol:fakepw8 \"$S/x\""}`, "fakepw8", "$S/x"},
	} {
		out, n := Text(tc.in)
		if n == 0 || strings.Contains(out, tc.secret) {
			t.Errorf("secret survived (n=%d): %q", n, out)
		}
		if !strings.Contains(out, tc.keep) {
			t.Errorf("lost %q: %q", tc.keep, out)
		}
	}
}

func TestCookieHeaderRedactsWholeValue(t *testing.T) {
	for _, tc := range []struct{ in, keep string }{
		{"Cookie: a=1; session=FAKESESSION", "Cookie: "},
		{"Set-Cookie: session=FAKESESSION; Path=/; HttpOnly\r\nX-Other: ok", "X-Other: ok"},
		{`curl -H 'Cookie: a=1; session=FAKESESSION' https://example.test`, "https://example.test"},
	} {
		out, n := Text(tc.in)
		if n == 0 || strings.Contains(out, "FAKESESSION") {
			t.Errorf("cookie survived (n=%d): %q", n, out)
		}
		if !strings.Contains(out, tc.keep) {
			t.Errorf("lost %q: %q", tc.keep, out)
		}
		if again, m := Text(out); m != 0 || again != out {
			t.Errorf("second pass changed %q -> %q", out, again)
		}
	}
}

func TestTextRedactsJSONInStringAndUserinfo(t *testing.T) {
	cases := []struct {
		name, in, secret, keep string
	}{
		{"json token in body", `curl "$S/search" -d '{"query":"x","token":"fakesekrit"}'`, "fakesekrit", `"query":"x"`},
		{"json authorization with space", `-d '{"authorization": "Bearer fakesekrit"}'`, "fakesekrit", `"authorization": "`},
		{"escaped json", `curl -d "{\"api_key\":\"fakesekrit\"}"`, "fakesekrit", `\"api_key\":\"`},
		{"json private_key", `--json '{"private_key":"fakesekrit"}'`, "fakesekrit", `"private_key":"`},
		{"userinfo user and password", "https://alice:fakesekrit@quipu.test/search", "fakesekrit", "@quipu.test/search"},
		{"userinfo token only", "https://fakesekrit@git.test/repo.git", "fakesekrit", "@git.test/repo.git"},
		{"private_token param", "https://git.test/api?private_token=fakesekrit&x=1", "fakesekrit", "&x=1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, n := Text(tc.in)
			if n == 0 || strings.Contains(out, tc.secret) {
				t.Fatalf("secret survived (n=%d): %q", n, out)
			}
			if !strings.Contains(out, tc.keep) {
				t.Fatalf("lost surrounding text %q: %q", tc.keep, out)
			}
		})
	}
}

func TestInputRulesOnlyApplyToInputs(t *testing.T) {
	for _, in := range []string{
		`stdout: {"key":"PROJ-1","sort_key":"b"}`,
		`curl "$S/search?key=fakesekrit"`,
	} {
		if out, n := Text(in); n != 0 || out != in {
			t.Errorf("response text changed %q -> %q", in, out)
		}
		if out, _ := InputText(in); !strings.Contains(out, Marker) {
			t.Errorf("input not redacted: %q", out)
		}
	}
	if SecretKey("sshKey") || !InputSecretKey("sshKey") || !InputSecretKey("private_key") {
		t.Error("key-suffix rule must apply to inputs only")
	}
}

func TestInputJSONAppliesInputRules(t *testing.T) {
	raw := json.RawMessage(`{"command":"x 'https://h/?key=fakeJSONKey1'","sshKey":"fakeJSONKey2","key":"PROJ-1x"}`)
	out, n, ok := InputJSON(raw)
	if !ok || n < 3 {
		t.Fatalf("InputJSON n=%d ok=%v: %s", n, ok, out)
	}
	for _, secret := range []string{"fakeJSONKey1", "fakeJSONKey2"} {
		if strings.Contains(string(out), secret) {
			t.Errorf("%q kept: %s", secret, out)
		}
	}
	if resp, m, _ := JSON(json.RawMessage(`{"key":"PROJ-1"}`)); m != 0 || string(resp) != `{"key":"PROJ-1"}` {
		t.Errorf("response rules changed a data key: %s", resp)
	}
}

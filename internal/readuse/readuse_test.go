package readuse

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/config"
)

func TestDefaultIsNeutral(t *testing.T) {
	c := Default()
	if c.Enabled {
		t.Error("export enabled by default")
	}
	if c.ItemPattern() != nil {
		t.Error("an item pattern by default")
	}
	for _, name := range []string{"mcp__quipu__quipu_search", "Bash"} {
		if c.IsRead(name, []string{"curl"}, json.RawMessage(`{"command":"curl x"}`)) {
			t.Errorf("default classifier called %s a read", name)
		}
	}
	if c.Seed("job-x") != "job-x" {
		t.Error("default classifier stripped a prefix")
	}
	if c.JobRecord != DefaultJobRecord {
		t.Errorf("job record = %+v", c.JobRecord)
	}
}

func TestWriteToolsWinOverReadTools(t *testing.T) {
	c, err := New(&config.EntityUse{ReadTools: []string{"MCP__*QUIPU*"}, WriteTools: []string{"*import*"}})
	if err != nil {
		t.Fatal(err)
	}
	if !c.IsRead("mcp__quipu__quipu_search", nil, nil) || c.IsRead("mcp__quipu__quipu_import", nil, nil) {
		t.Error("read/write globs misapplied")
	}
}

func TestNewRejectsBadPatterns(t *testing.T) {
	if _, err := New(&config.EntityUse{ItemPattern: "("}); err == nil {
		t.Error("bad item_pattern accepted")
	}
	if _, err := New(&config.EntityUse{ReadTools: []string{"["}}); err == nil {
		t.Error("bad read_tools glob accepted")
	}
}

// testAllowlist is a synthetic deployment's read allowlist.
func testAllowlist(t *testing.T) *Classifier {
	t.Helper()
	c, err := New(&config.EntityUse{
		ReadCommands: []string{"sd show", "sd list", "sd ready", "sd search", "sd comments list", "sd query",
			"cy recall", "cy show", "cy search", "curl"},
		Flags:      map[string][]string{"sd": {"--json"}, "cy": {"--json"}},
		ValueFlags: map[string][]string{"sd": {"--db", "--limit", "-l", "-f", "-p"}},
		ReadPaths:  []string{"/search", "/query", "/api/*/ask"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Shell calls that are reads: each must match the allowlist.
var shellReads = []string{
	`sd show proj-1`,
	`sd list`,
	`sd ready`,
	`sd --json show proj-1`,
	`sd --db x show proj-1`,
	`sd --db=x show proj-1`,
	`sd show proj-1 --json`,
	`sd -l 5 list`,
	`sd comments list proj-1`,
	`sd search -- --create`,
	`cy recall decision`,
	`cy --json show x`,
	`curl -s $Q/entity/x`,
	`curl -s "$Q/search?q=x"`,
	`curl https://q.test/entity/x`,
	`curl -sI https://q.test/entity/x`,
	`curl -sSfL -H 'Accept: text/turtle' --max-time 5 "$Q/entity/x"`,
	`curl -s "$Q/search" -d '{"query":"x"}'`,
	`curl -sd '{}' "$Q/search"`,
	`curl -XPOST https://q.test/api/v1/ask -d '{}'`,
	`curl -X GET "$Q/entity/x"`,
	`curl -sXGET "$Q/entity/x"`,
	`curl -I -X HEAD "$Q/entity/x"`,
	`curl -G "$Q/entity/x"`,
	`sd show proj-1 && sd list`,
	`sd show proj-1; cy recall decision`,
	`sd show proj-1 > out.json`,
	`Q=https://q.test; curl -s "$Q/entity/x"`,
	`for i in a b; do sd show $i; done`,
}

// Shell calls that are not reads: writes in every form the reviews found,
// and anything the allowlist does not name or dp cannot parse.
var shellWrites = []string{
	`sd create --title x`,
	`sd --json update proj-1 --status done`,
	`sd comment proj-1 "done"`,
	`sd close proj-1`,
	`sd --db x create`,
	`sd --db=x create`,
	`sd -l 5 create`,
	`sd --unknown x show proj-1`,
	`sd show proj-1 --force`,
	`sd comments add proj-1 x`,
	`sd comments`,
	`sd --db`,
	`sd $CMD proj-1`,
	`sd show proj-1 && sd close proj-1`,
	`sd show proj-1; xargs sd create`,
	`sd show proj-1; sh -c 'sd create x'`,
	`sd show $(sd create x)`,
	`cy record decision x`,
	`curl -sX DELETE $Q/entity/x`,
	`curl -sXPOST $Q/entity/x`,
	`curl -sXPOST $Q/import -d @f`,
	`curl -sd {} $Q/import`,
	`curl -X POST "$Q/import" -d @f.ttl`,
	`curl -X POST https://q.test/import -d '{}'`,
	`curl --request=POST https://q.test/import`,
	`curl --request POST https://q.test/import`,
	`curl "$Q/episode" --data-binary @f`,
	`curl "$Q/episode" --json '{}'`,
	`curl -F file=@x https://q.test/upload`,
	`curl -sF file=@x https://q.test/upload`,
	`curl -T f.ttl https://q.test/search`,
	`curl -X PUT "$Q/search"`,
	`curl -X PATCH "$Q/entity/x"`,
	`curl -X DELETE "$Q/entity/x"`,
	`curl -X GET "$Q/import" -d x`,
	// A body flag on a GET or HEAD, even to a read path.
	`curl -X GET "$Q/search" -d x`,
	`curl -X GET "$Q/entity/x" -d x`,
	`curl -sXGET -dx "$Q/search"`,
	`curl --request=GET "$Q/search" --data-raw x`,
	`curl --request GET "$Q/search" --data-binary @f`,
	`curl --request GET "$Q/search" --data-urlencode q=x`,
	`curl -X GET "$Q/search" --json '{}'`,
	`curl -X GET "$Q/search" -F a=b`,
	`curl -X GET "$Q/search" --form a=b`,
	`curl -X GET "$Q/search" --form-string a=b`,
	`curl -X GET "$Q/search" -T f`,
	`curl -X GET "$Q/search" --upload-file f`,
	`curl -X HEAD "$Q/search" -d x`,
	`curl -I "$Q/search" -d x`,
	`curl -G "$Q/search" -d q=x`,
	`curl -G -X POST "$Q/search" -d q=x`,
	`curl -G https://q.test/import -d q=x`,
	// Any non-read or unknown part beside a real read.
	`sd --json show proj-1 | head`,
	`git log && curl -s "$Q/search?q=x"`,
	`git log && sd show proj-1`,
	`sd show proj-1; bash script.sh`,
	`bash script.sh; sd show proj-1`,
	`sh -c 'echo x'; sd show proj-1`,
	`eval "$X"; sd show proj-1`,
	`$SD show proj-1`,
	// Indirect parts.
	"cat <<EOF > f.sh\nsd create x\nEOF\nsd show proj-1",
	"sd show proj-1 <<EOF\nx\nEOF",
	"sd show proj-1 <<-EOF\n\tx\n\tEOF",
	`sd show proj-1 <<< x`,
	`echo $(date); sd show proj-1`,
	`sd show $(echo proj-1)`,
	"sd show `echo proj-1`",
	`x=$(sd list); sd show $x`,
	`sd show <(sd list)`,
	`f() { sd show proj-1; }; f`,
	`export X=1; sd show proj-1`,
	`[[ -n x ]] && sd show proj-1`,
	`(( 1 )) && sd show proj-1`,
	`time sd show proj-1`,
	`curl -K cfg "$Q/search"`,
	`curl --config cfg "$Q/search"`,
	`curl -s "$Q/search" : -X DELETE "$Q/entity/x"`,
	`curl -s "$Q/search" --next -X DELETE "$Q/entity/x"`,
	`curl --frobnicate "$Q/entity/x"`,
	`curl -d x`,
	`curl -s`,
	`curl -s "$Q/search" -d '{}' && curl -X POST "$Q/import" -d '{}'`,
	`git status`,
	`sd show 'unterminated`,
}

func TestShellReadAllowlist(t *testing.T) {
	c := testAllowlist(t)
	argv0 := []string{"sd", "cy", "curl", "git", "xargs", "sh", "bash", "eval", "cat", "echo", "head"}
	check := func(cmd string, want bool) {
		t.Helper()
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if got := c.IsRead("Bash", argv0, in); got != want {
			t.Errorf("IsRead(%q) = %v, want %v", cmd, got, want)
		}
	}
	for _, cmd := range shellReads {
		check(cmd, true)
	}
	for _, cmd := range shellWrites {
		check(cmd, false)
	}
	// A shell read with no command to check is not a read.
	if c.IsRead("Bash", []string{"sd"}, nil) {
		t.Error("shell call without a command called a read")
	}
	// Codex's exec_command input names the command "cmd".
	if !c.IsRead("exec_command", []string{"sd"}, json.RawMessage(`{"cmd":"sd show proj-1"}`)) {
		t.Error("cmd field not read")
	}
}

// Every read stops being one when the allowlist does not name it: a read is
// a positive match, never the absence of a write rule.
func TestShellReadsNeedTheAllowlist(t *testing.T) {
	bare, err := New(&config.EntityUse{ReadPaths: []string{"/search"}})
	if err != nil {
		t.Fatal(err)
	}
	argv0 := []string{"sd", "cy", "curl", "git"}
	for _, cmd := range append(append([]string{}, shellReads...), shellWrites...) {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if bare.IsRead("Bash", argv0, in) {
			t.Errorf("IsRead(%q) with no read_commands = true", cmd)
		}
	}
}

func TestCurlPostNeedsReadPaths(t *testing.T) {
	c, err := New(&config.EntityUse{ReadCommands: []string{"curl"}})
	if err != nil {
		t.Fatal(err)
	}
	in := func(cmd string) json.RawMessage { b, _ := json.Marshal(map[string]string{"command": cmd}); return b }
	if !c.IsRead("Bash", []string{"curl"}, in(`curl -s "$Q/entity/x"`)) {
		t.Error("a GET with no read_paths is not a read")
	}
	if c.IsRead("Bash", []string{"curl"}, in(`curl -s "$Q/search" -d '{}'`)) {
		t.Error("a POST with no read_paths is a read")
	}
}

func TestReadCommandsRejectsBareProgram(t *testing.T) {
	for _, rc := range []string{"readprog", "curl show"} {
		if _, err := New(&config.EntityUse{ReadCommands: []string{rc}}); err == nil {
			t.Errorf("read_commands %q accepted", rc)
		}
	}
	c, err := New(&config.EntityUse{ReadCommands: []string{"readprog show", "otherprog recall", "readprog list", "curl"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(c.Programs(), ","); got != "readprog,otherprog,curl" {
		t.Errorf("Programs() = %q", got)
	}
}

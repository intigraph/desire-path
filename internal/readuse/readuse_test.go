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
	`sd --json show proj-1 | tee f`,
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

// A read whose later pipeline stages are only pure output filters stays a
// read.
var filterReads = []string{
	`sd --json show proj-1 | head`,
	`sd --json show proj-1 | head -n 5`,
	`sd --json show proj-1 | head -n5`,
	`sd --json show proj-1 | head -20`,
	`sd --json show proj-1 | tail -n 3`,
	`sd list | wc -l`,
	`curl -s "$Q/entity/x" | jq .x`,
	`curl -s "$Q/entity/x" | jq -r '.items[] | .id'`,
	`curl -s "$Q/entity/x" | jq -rc --arg k v '.[$k]'`,
	`curl -s "$Q/entity/x" | jq --indent 2 .`,
	`curl -s "$Q/search" -d '{"query":"x"}' | jq '.results[0]' | head -n 20`,
	`sd list | sort -rn -k2 | uniq -c`,
	`sd list | cut -d' ' -f1 | tr a-z A-Z`,
	`sd list | tr -d '\r'`,
	`sd list | grep proj`,
	`sd list | grep -iv -- -x`,
	`sd list | grep -e a -e b`,
	`sd list | grep -E 'a|b' --color=never`,
	`sd list | egrep -c 'a|b'`,
	`sd list | rg -i proj`,
	`sd list | column -t -s ,`,
	`sd list | grep "$PAT"`,
	`sd show proj-1 && sd list | head`,
	`sd show proj-1 > out.json | head`,
}

// A filter that writes a file, reads a file, runs a program, or is not on
// the allowlist makes the command not a read; and nothing beside a read
// becomes allowed by a pipe.
var filterWrites = []string{
	// Output redirects and tee.
	`sd list | head > f`,
	`sd list | jq . >> f`,
	`sd list | jq . 2>/dev/null`,
	`sd list | tee f`,
	`sd list | jq . | tee -a f`,
	// File operands.
	`sd list | head f`,
	`sd list | head -n 5 f`,
	`sd list | jq .x f.json`,
	`sd list | grep x f`,
	`sd list | grep -r x .`,
	`sd list | grep -R x`,
	`sd list | grep -rn x .`,
	`sd list | grep -f pats`,
	`sd list | grep --file=pats`,
	`sd list | grep --file pats`,
	`sd list | rg -f pats`,
	`sd list | rg --pre cmd x`,
	`sd list | wc -l f`,
	`sd list | wc --files0-from=f`,
	`sd list | uniq - out`,
	`sd list | column -t f`,
	`sd list | head < f`,
	// jq reading or loading files.
	`curl -s "$Q/entity/x" | jq --rawfile x f .`,
	`curl -s "$Q/entity/x" | jq --slurpfile x f .`,
	`curl -s "$Q/entity/x" | jq -f prog.jq`,
	`curl -s "$Q/entity/x" | jq --from-file prog.jq`,
	`curl -s "$Q/entity/x" | jq -L lib .`,
	`curl -s "$Q/entity/x" | jq --args . a b`,
	`curl -s "$Q/entity/x" | jq`,
	// sort writing a file or running a program.
	`sd list | sort -o f`,
	`sd list | sort -ro f`,
	`sd list | sort --output=f`,
	`sd list | sort -T dir`,
	`sd list | sort --compress-program=gzip`,
	// tail following.
	`sd list | tail -f`,
	// Interactive pagers and other programs.
	`sd list | less`,
	`sd list | more`,
	`sd list | xargs sd close`,
	`sd list | sh`,
	`sd list | awk '{print}'`,
	`sd list | sed -n 1p`,
	`sd list | ./head`,
	`sd list | /usr/bin/head`,
	`sd list | X=1 head`,
	`sd list | ! head`,
	`sd list | (head)`,
	`sd list | { head; }`,
	// Expansions and globs that could become flags or files.
	`sd list | grep $PAT`,
	`sd list | jq .x *`,
	`sd list | head -n $N`,
	// A filter first, a non-read first, or a filter outside a pipeline.
	`head f | sd show proj-1`,
	`git log | head`,
	`cat f | jq .`,
	`sd list; head f`,
	`sd list && wc -l`,
	`sd show proj-1 && rm x`,
	`sd show proj-1 && rm x | head`,
	`sd show proj-1 |& head`,
	`sd list | head; rm x`,
	`sd list | head && bash script.sh`,
	`sd list | jq "$(cat f)"`,
	"sd list | jq . <<EOF\nx\nEOF",
}

func TestPipeFilters(t *testing.T) {
	c := testAllowlist(t)
	argv0 := []string{"sd", "curl", "head", "jq", "git", "cat", "rm"}
	for _, cmd := range filterReads {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if !c.IsRead("Bash", argv0, in) {
			t.Errorf("IsRead(%q) = false, want true", cmd)
		}
	}
	for _, cmd := range filterWrites {
		in, _ := json.Marshal(map[string]string{"command": cmd})
		if c.IsRead("Bash", argv0, in) {
			t.Errorf("IsRead(%q) = true, want false", cmd)
		}
	}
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
	for _, cmd := range append(append(append([]string{}, shellReads...), shellWrites...), filterReads...) {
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

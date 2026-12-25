package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
)

// hookCase is one command dp init (or dp pave --hook, or the hook bundle)
// installs as a tool-call hook and that opens the store.
type hookCase struct {
	name    string
	args    []string
	payload func(codex string) string
	// records says the hook writes a record, so a store it cannot use is
	// counted as a store_migrating miss. A pave hook only reads rules and
	// has no opinion on such a store.
	records bool
}

var hookCases = []hookCase{
	{"ingest claude-code", []string{"ingest", "--source", "claude-code"},
		func(string) string { return claudeHookPayload }, true},
	{"ingest cursor", []string{"ingest", "--source", "cursor"},
		func(string) string {
			return `{"hook_event_name":"postToolUseFailure","tool_name":"edit_file","tool_input":{"file_path":"/x"},"error_message":"denied","conversation_id":"c1","cwd":"/work"}`
		}, true},
	{"ingest kiro", []string{"ingest", "--source", "kiro"},
		func(string) string { return kiroHookPayload }, true},
	{"record kiro", []string{"record", "--source", "kiro"},
		func(string) string { return kiroHookPayload }, true},
	{"record claude-code", []string{"record", "--source", "claude-code"},
		func(string) string { return claudeHookPayload }, true},
	{"ingest codex", []string{"ingest", "--source", "codex"},
		func(codex string) string { return codex }, true},
	{"adoption-hook post (codex)", []string{"adoption-hook", "--phase", "post"},
		func(codex string) string { return codex }, true},
	{"pave-correct", []string{"pave-correct"},
		func(string) string { return paveCorrectPayload }, false},
	{"pave-check", []string{"pave-check"},
		func(string) string { return paveCheckPayload }, false},
}

const kiroHookPayload = `{"hook_event_name":"postToolUse","cwd":"/work","tool_name":"shell","tool_input":{"command":"bad-cmd"},"tool_response":{"success":false,"result":["command not found"]}}`

// The failing command matches the alias the tests seed, so a pave hook that
// read the store would answer.
const paveCorrectPayload = `{"session_id":"c1","hook_event_name":"PostToolUseFailure","tool_name":"Bash","tool_input":{"command":"scp -r file.txt host:/"},"error":"unknown flag: -r"}`
const paveCheckPayload = `{"hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"scp -r file.txt host:/"}}`

func runHookCommand(t *testing.T, args []string, stdin string) (stdout string, err error) {
	t.Helper()
	pipeStdin(t, stdin)
	oldStdout := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	var stderr bytes.Buffer
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs(append(append([]string{}, args...), "--db", dbPath))
	err = rootCmd.Execute()
	w.Close()
	os.Stdout = oldStdout
	rootCmd.SetErr(nil)
	var buf bytes.Buffer
	buf.ReadFrom(r)
	return buf.String(), err
}

// seedPaveRule stores a rule the pave payloads above match.
func seedPaveRule(t *testing.T) {
	t.Helper()
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetAlias(context.Background(), model.Alias{
		From: "r", To: "R", Tool: "Bash", Param: "command", Command: "scp", MatchKind: "flag",
	}); err != nil {
		t.Fatal(err)
	}
}

func makeStoreOlder(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE schema_version SET version = version - 1`); err != nil {
		t.Fatal(err)
	}
}

// Every hook command, on a store that is missing or older than this release,
// returns within its limit, changes nothing and leaves the store openable. A
// recording hook counts store_migrating; a pave hook allows silently.
func TestEveryHookCommandNeverCreatesOrMigratesTheStore(t *testing.T) {
	for _, hc := range hookCases {
		for _, state := range []string{"missing", "older"} {
			t.Run(hc.name+"/"+state, func(t *testing.T) {
				codex := codexHookEnv(t)
				t.Setenv("CLAUDE_PROJECT_DIR", "/work")
				t.Setenv("DP_HOOK_TIME_LIMIT", "300ms")
				seedPaveRule(t)
				if state == "missing" {
					if err := os.Remove(dbPath); err != nil {
						t.Fatal(err)
					}
				} else {
					makeStoreOlder(t)
				}
				before, _ := os.ReadFile(dbPath)

				started := time.Now()
				out, err := runHookCommand(t, hc.args, hc.payload(codex))
				if took := time.Since(started); took > 300*time.Millisecond+hookTestMargin {
					t.Fatalf("hook held the call for %v", took)
				}
				if err != nil || out != "" {
					t.Fatalf("hook must exit 0 with no stdout: err=%v stdout=%q", err, out)
				}
				want := 0
				if hc.records {
					want = 1
				}
				if st := hookMisses(t); st.Total != want || st.ByReason[missStoreMigrating] != want {
					t.Fatalf("misses = %+v, want %d store_migrating", st, want)
				}
				if state == "missing" {
					if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
						t.Fatalf("the hook created the store: %v", err)
					}
					return
				}
				after, _ := os.ReadFile(dbPath)
				if !bytes.Equal(before, after) {
					t.Fatal("the hook changed the store")
				}
				st, err := store.Status(dbPath)
				if err != nil || st.Version != st.Current-1 {
					t.Fatalf("store after the hook: %+v, %v", st, err)
				}
				// Still openable: the next ordinary command migrates it.
				s, err := store.New(dbPath)
				if err != nil {
					t.Fatalf("store not openable after the hook: %v", err)
				}
				s.Close()
			})
		}
	}
}

// Once dp migrate has run, the same hooks record (or answer) again.
func TestHooksWorkAfterDpMigrate(t *testing.T) {
	for _, hc := range hookCases {
		t.Run(hc.name, func(t *testing.T) {
			codex := codexHookEnv(t)
			t.Setenv("CLAUDE_PROJECT_DIR", "/work")
			seedPaveRule(t)
			makeStoreOlder(t)
			if out, err := runHookCommand(t, []string{"migrate"}, ""); err != nil || !strings.Contains(out, "->") {
				t.Fatalf("dp migrate: err=%v out=%q", err, out)
			}
			if hc.name == "pave-check" {
				// An alias that matches makes pave-check exit 2 (os.Exit),
				// which a test process cannot survive; a store it opens
				// without a match allows with no output.
				out, err := runHookCommand(t, hc.args, `{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{}}`)
				if err != nil || out != "" {
					t.Fatalf("err=%v out=%q", err, out)
				}
				return
			}
			out, err := runHookCommand(t, hc.args, hc.payload(codex))
			if err != nil {
				t.Fatal(err)
			}
			if st := hookMisses(t); st.Total != 0 {
				t.Fatalf("misses = %+v", st)
			}
			if !hc.records {
				if !strings.Contains(out, "Auto-correction available") {
					t.Fatalf("pave-correct did not read the migrated store: %q", out)
				}
				return
			}
			s, err := store.NewCurrent(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if rows, err := s.ListInvocations(context.Background(), store.InvocationOpts{}); err != nil || len(rows) != 1 {
				t.Fatalf("invocations=%d err=%v", len(rows), err)
			}
		})
	}
}

// Every hook line dp installs that opens the store is in hookCases.
func TestHookCasesCoverInstalledHooks(t *testing.T) {
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	var installed []string
	for _, name := range []string{"claude-code", "cursor", "kiro"} {
		for _, all := range []bool{false, true} {
			inst, ok := source.Get(name).(source.Installer)
			if !ok {
				t.Fatalf("%s has no installer", name)
			}
			path := map[string]string{
				"claude-code": settings,
				"cursor":      filepath.Join(dir, "cursor.json"),
				"kiro":        filepath.Join(dir, "kiro", fmt.Sprint(all)),
			}[name]
			if err := inst.Install(source.InstallOpts{SettingsPath: path, TrackAll: all}); err != nil {
				t.Fatal(err)
			}
		}
	}
	walkCommands(t, dir, func(c string) { installed = append(installed, c) })
	b, err := json.Marshal(HookBundle())
	if err != nil {
		t.Fatal(err)
	}
	var bundle any
	_ = json.Unmarshal(b, &bundle)
	collectCommands(bundle, func(c string) { installed = append(installed, c) })
	installed = append(installed, dpPaveCheckCommand, dpPaveCorrectCommand)

	// Hooks that never open the desire store.
	noStore := []string{"dp signpost", "dp signpost-prefetch", "dp hooks signpost-evidence", "dp adoption-hook --phase pre"}
	covered := func(c string) bool {
		for _, p := range noStore {
			if strings.HasPrefix(c, p) {
				return true
			}
		}
		for _, hc := range hookCases {
			if strings.HasPrefix(c, "dp "+strings.Join(hc.args, " ")) {
				return true
			}
		}
		return false
	}
	if len(installed) < 5 {
		t.Fatalf("found only %v", installed)
	}
	for _, c := range installed {
		if !covered(c) {
			t.Errorf("hook command %q is not tested against an older store", c)
		}
	}
}

func walkCommands(t *testing.T, dir string, fn func(string)) {
	t.Helper()
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(p, ".json") {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		var v any
		if json.Unmarshal(raw, &v) == nil {
			collectCommands(v, fn)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func collectCommands(v any, fn func(string)) {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			if s, ok := val.(string); ok && k == "command" && strings.HasPrefix(s, "dp ") {
				fn(s)
			}
			collectCommands(val, fn)
		}
	case []any:
		for _, val := range x {
			collectCommands(val, fn)
		}
	}
}

// dp migrate creates or upgrades the store, says from which schema to which,
// and is a no-op that exits 0 on a current store.
func TestMigrateIsIdempotentAndSaysWhatItDid(t *testing.T) {
	codexHookEnv(t)
	cur := schemaNow(t)
	makeStoreOlder(t)
	out, err := runHookCommand(t, []string{"migrate"}, "")
	if err != nil || !strings.Contains(out, fmt.Sprintf("schema %d -> %d", cur-1, cur)) {
		t.Fatalf("older store: err=%v out=%q", err, out)
	}
	out, err = runHookCommand(t, []string{"migrate"}, "")
	if err != nil || !strings.Contains(out, fmt.Sprintf("is current (schema %d)", cur)) {
		t.Fatalf("current store: err=%v out=%q", err, out)
	}
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	out, err = runHookCommand(t, []string{"migrate", "--json"}, "")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		From, To int
		Migrated bool
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.From != 0 || got.To != cur || !got.Migrated {
		t.Fatalf("missing store: %+v %v %q", got, err, out)
	}
}

func schemaNow(t *testing.T) int {
	t.Helper()
	st, err := store.Status(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	return st.Current
}

// While the store needs a migration, dp stats says so, counts the calls
// missed since, names the remedy, and leaves the store as it is.
func TestStatsReportsAStoreThatNeedsMigration(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	cur := schemaNow(t)
	makeStoreOlder(t)
	// A miss from before the store was last written is not counted.
	old := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	if err := os.WriteFile(hookMissPath(), []byte(old+" store_migrating claude-code\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := runIngestHook(t, "claude-code", claudeHookPayload); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runHookCommand(t, []string{"stats"}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		fmt.Sprintf("Store needs migration (schema %d, this release needs %d)", cur-1, cur),
		"2 calls missed as store_migrating since",
		"Remedy: run dp migrate.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stats does not say %q:\n%s", want, out)
		}
	}
	out, err = runHookCommand(t, []string{"stats", "--invocations", "--json"}, "")
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Store struct {
			NeedsMigration  bool   `json:"needs_migration"`
			Schema          int    `json:"schema"`
			MigratingMisses int    `json:"store_migrating_misses"`
			Remedy          string `json:"remedy"`
		} `json:"store"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || !got.Store.NeedsMigration ||
		got.Store.Schema != cur-1 || got.Store.MigratingMisses != 2 || got.Store.Remedy != "run dp migrate" {
		t.Fatalf("stats --json store = %+v, %v\n%s", got.Store, err, out)
	}
	if st, _ := store.Status(dbPath); st.Version != cur-1 {
		t.Fatalf("dp stats migrated the store: %+v", st)
	}

	if _, err := runHookCommand(t, []string{"migrate"}, ""); err != nil {
		t.Fatal(err)
	}
	out, err = runHookCommand(t, []string{"stats", "--json=false", "--invocations=false"}, "")
	if err != nil || strings.Contains(out, "needs migration") || !strings.Contains(out, "Total desires:") {
		t.Fatalf("after dp migrate: err=%v\n%s", err, out)
	}
}

// dp stats on a store that does not exist yet creates it (quick at any
// size) and says how many calls were missed before it existed.
func TestStatsCreatesAMissingStoreAndSaysWhatWasMissed(t *testing.T) {
	codexHookEnv(t)
	t.Setenv("CLAUDE_PROJECT_DIR", "/work")
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	if _, err := runIngestHook(t, "claude-code", claudeHookPayload); err != nil {
		t.Fatal(err)
	}
	out, err := runHookCommand(t, []string{"stats"}, "")
	if err != nil || !strings.Contains(out, "1 calls were missed as store_migrating before it existed") {
		t.Fatalf("err=%v\n%s", err, out)
	}
	if st, err := store.Status(dbPath); err != nil || st.NeedsMigration() {
		t.Fatalf("store after dp stats: %+v, %v", st, err)
	}
}

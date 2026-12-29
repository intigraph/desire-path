package cli

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const agySuccess = `{"session_id":"s","tool_use_id":"c","tool_name":"Bash","hook_event_name":"PostToolUse","tool_input":{"command":"private"},"tool_response":{"error":""}}`

func receiptDB(t *testing.T) *sql.DB {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("DP_HOOK_SPOOL", "1")
	t.Setenv("DP_QUIPU_REVIEW", "0")
	oldCfg, oldDB, oldMode, oldClock := configPath, dbPath, storeMode, hookClockStart
	t.Cleanup(func() { configPath, dbPath, storeMode, hookClockStart = oldCfg, oldDB, oldMode, oldClock })
	configPath, dbPath, storeMode, hookClockStart = filepath.Join(dir, "config.toml"), filepath.Join(dir, "dp.db"), "", time.Now
	if err := prepareStore(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func checkReceipt(t *testing.T, input, want string) {
	t.Helper()
	var out bytes.Buffer
	err := runAgyReceipt(strings.NewReader(input), &out)
	if want == "" {
		if !errors.Is(err, errAgyReceipt) || out.Len() != 0 {
			t.Fatalf("unexpected output %q, error %v", out.String(), err)
		}
	} else if err != nil || out.String() != want+"\n" {
		t.Fatalf("got %q, error %v", out.String(), err)
	}
}

func TestAgyReceipt(t *testing.T) {
	db := receiptDB(t)
	checkReceipt(t, agySuccess, `{"payload":"agy-completion-v1","source":"agy","session_id":"s","tool_use_id":"c","outcome":"success","recorded":true}`)
	checkReceipt(t, agySuccess, "")
	failure := strings.NewReplacer("PostToolUse", "PostToolUseFailure", `"error":""`, `"error":"private error"`).Replace(agySuccess)
	checkReceipt(t, failure, "")
	checkReceipt(t, strings.Replace(failure, `"c"`, `"d"`, 1), `{"payload":"agy-completion-v1","source":"agy","session_id":"s","tool_use_id":"d","outcome":"failure","recorded":true}`)
	var rows, failed, desires int
	if err := db.QueryRow("SELECT count(*),sum(is_error),(SELECT count(*) FROM desires) FROM invocations WHERE source='agy'").Scan(&rows, &failed, &desires); err != nil {
		t.Fatal(err)
	}
	if rows != 2 || failed != 1 || desires != 1 {
		t.Fatalf("rows %d failed %d desires %d", rows, failed, desires)
	}
}

func TestAgyReceiptIgnoredReplay(t *testing.T) {
	db := receiptDB(t)
	checkReceipt(t, agySuccess, `{"payload":"agy-completion-v1","source":"agy","session_id":"s","tool_use_id":"c","outcome":"success","recorded":true}`)
	if _, err := db.Exec("CREATE TRIGGER skip BEFORE INSERT ON invocations BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, agySuccess, "")
}

func TestAgyReceiptRejected(t *testing.T) {
	db := receiptDB(t)
	for _, tt := range []struct{ name, from, to string }{
		{"missing session", `"s"`, `" "`},
		{"missing call", "tool_use_id", "call_id"},
		{"duplicate", `"c"`, `"x","tool_use_id":"c"`},
		{"duplicate error", `"error":""`, `"error":"private","error":""`},
		{"unsupported", "PostToolUse", "PreToolUse"},
		{"wrong failure", "PostToolUse", "PostToolUseFailure"},
		{"wrong success", `"error":""`, `"error":"private"`},
		{"secret id", `"c"`, `"Authorization: Bearer abcdefghijklmnopqrstuvwxyz"`},
		{"trailing", "}}", "}}{}"},
	} {
		t.Run(tt.name, func(t *testing.T) { checkReceipt(t, strings.Replace(agySuccess, tt.from, tt.to, 1), "") })
	}
	storeMode = "remote"
	checkReceipt(t, agySuccess, "")
	storeMode = ""
	if err := os.WriteFile(configPath, []byte("track_tools = [\"Read\"]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, agySuccess, "")
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM invocations").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("rows %d error %v", rows, err)
	}
}

func TestAgyReceiptUnconfirmed(t *testing.T) {
	for _, tt := range []struct{ name, action string }{
		{"missing", "SELECT RAISE(IGNORE)"},
		{"failed", "SELECT RAISE(ABORT,'private')"},
		{"timestamp", "UPDATE invocations SET timestamp='2000-01-01T00:00:00Z'"},
		{"session", "UPDATE invocations SET instance_id='other'"},
		{"call", "UPDATE invocations SET metadata='{}'"},
		{"source", "UPDATE invocations SET source='other'"},
		{"outcome", "UPDATE invocations SET is_error=1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := receiptDB(t)
			when := "AFTER"
			if strings.HasPrefix(tt.action, "SELECT") {
				when = "BEFORE"
			}
			if _, err := db.Exec("CREATE TRIGGER tamper " + when + " INSERT ON invocations BEGIN " + tt.action + "; END"); err != nil {
				t.Fatal(err)
			}
			checkReceipt(t, agySuccess, "")
		})
	}
}

func TestAgyReceiptMissingDesire(t *testing.T) {
	db := receiptDB(t)
	if _, err := db.Exec("CREATE TRIGGER drop_failure BEFORE INSERT ON desires BEGIN SELECT RAISE(IGNORE); END"); err != nil {
		t.Fatal(err)
	}
	failure := strings.NewReplacer("PostToolUse", "PostToolUseFailure", `"error":""`, `"error":"private error"`).Replace(agySuccess)
	checkReceipt(t, failure, "")
}

type corruptConfigReader struct {
	input *strings.Reader
}

func (r corruptConfigReader) Read(p []byte) (int, error) {
	if err := os.WriteFile(configPath, []byte("invalid = ["), 0600); err != nil {
		return 0, err
	}
	return r.input.Read(p)
}

func TestAgyReceiptConfigDrift(t *testing.T) {
	for _, tt := range []struct {
		name, policy string
		filtered     bool
	}{
		{"withheld", `no_store = ["source:agy"]`, false},
		{"filtered", `track_tools = ["Read"]`, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := receiptDB(t)
			if err := os.WriteFile(configPath, []byte(tt.policy), 0600); err != nil {
				t.Fatal(err)
			}
			failure := strings.NewReplacer("PostToolUse", "PostToolUseFailure", `"error":""`, `"error":"private error"`).Replace(agySuccess)
			var out bytes.Buffer
			err := runAgyReceipt(corruptConfigReader{strings.NewReader(failure)}, &out)
			if tt.filtered {
				if !errors.Is(err, errAgyReceipt) || out.Len() != 0 {
					t.Fatalf("filtered call returned %q, %v", out.String(), err)
				}
			} else if err != nil || !strings.Contains(out.String(), `"recorded":true`) {
				t.Fatalf("withheld call returned %q, %v", out.String(), err)
			}
			want := 1
			if tt.filtered {
				want = 0
			}
			for _, query := range []string{
				"SELECT count(*), count(*) FILTER (WHERE error LIKE '%private%' OR metadata LIKE '%private%') FROM invocations",
				"SELECT count(*), count(*) FILTER (WHERE tool_input LIKE '%private%' OR error LIKE '%private%' OR metadata LIKE '%private%') FROM desires",
			} {
				var count, leaked int
				if err := db.QueryRow(query).Scan(&count, &leaked); err != nil {
					t.Fatal(err)
				}
				if count != want || leaked != 0 {
					t.Errorf("%s: rows %d, want %d, leaked %d", query, count, want, leaked)
				}
			}
		})
	}
}

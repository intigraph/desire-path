package cli

import (
	"bytes"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/model"
	"modernc.org/sqlite"
)

const successReply = `{"payload":"agy-completion-v1","source":"agy","session_id":"s","tool_use_id":"c","outcome":"success","recorded":true}`
const failureReply = `{"payload":"agy-completion-v1","source":"agy","session_id":"s","tool_use_id":"c","outcome":"failure","recorded":true}`

func failureEvent() string {
	return strings.NewReplacer("PostToolUse", "PostToolUseFailure", `"error":""`, `"error":"oops"`).Replace(agySuccess)
}

func recoveryDB(t *testing.T) *sql.DB {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("private POSIX key modes required")
	}
	db := receiptDB(t)
	old := agyRecoveryKey
	t.Cleanup(func() { agyRecoveryKey = old })
	agyRecoveryKey = filepath.Join(t.TempDir(), "fixture")
	if err := os.WriteFile(agyRecoveryKey, bytes.Repeat([]byte{42}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	return db
}

func evidenceCounts(t *testing.T, want ...int) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i, table := range []string{"invocations", "desires", "agy_completions", "recoveries"}[:len(want)] {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil || n != want[i] {
			t.Fatalf("%s count %d want %d: %v", table, n, want[i], err)
		}
	}
}

func evidenceSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.Exec(query); err != nil {
		t.Fatal(err)
	}
}

func TestAgyRecoveryDroppedReply(t *testing.T) {
	for _, tt := range []struct {
		name, input, reply string
		inv, des           int
	}{
		{"success", agySuccess, successReply, 1, 0},
		{"failure", failureEvent(), failureReply, 1, 1},
		{"argument", strings.Replace(agySuccess, "private", "st inbox -d x -", 1), successReply, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := recoveryDB(t)
			if err := runAgyReceipt(strings.NewReader(tt.input), io.Discard); err != nil {
				t.Fatal(err)
			}
			evidenceCounts(t, tt.inv, tt.des, 1, 0)
			var before, after int
			if err := db.QueryRow("PRAGMA data_version").Scan(&before); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				checkReceipt(t, tt.input, tt.reply)
			}
			if err := db.QueryRow("PRAGMA data_version").Scan(&after); err != nil || before != after {
				t.Fatalf("retry wrote database %d -> %d: %v", before, after, err)
			}
			evidenceCounts(t, tt.inv, tt.des, 1, 0)
		})
	}
}

func TestAgyRecoveryConcurrent(t *testing.T) {
	recoveryDB(t)
	cfg, err := config.LoadFrom(configPath)
	if err != nil {
		t.Fatal(err)
	}
	configureReadUse(cfg)
	for range 2 {
		done := make(chan error, 2)
		start := make(chan struct{})
		for range 2 {
			go func() {
				<-start
				r, err := recordAgyCompletion(&hookRun{}, []byte(failureEvent()), cfg, dbPath)
				if err == nil && r != (completionReceipt{"agy-completion-v1", "agy", "s", "c", "failure", true}) {
					err = errors.New("wrong receipt")
				}
				done <- err
			}()
		}
		close(start)
		for range 2 {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		evidenceCounts(t, 1, 1, 1, 0)
	}
}

func TestAgyRecoveryRefusal(t *testing.T) {
	for _, tt := range []struct{ name, query string }{
		{"timestamp", "UPDATE invocations SET timestamp='other'"},
		{"metadata", "UPDATE invocations SET metadata='{}'"},
		{"desire", "UPDATE desires SET category='other'"},
		{"missing invocation", "DELETE FROM invocations"},
		{"missing desire", "DELETE FROM desires"},
		{"missing proof", "DELETE FROM agy_completions"},
		{"tampered", "UPDATE agy_completions SET tag=zeroblob(32)"},
		{"extra invocation", "INSERT INTO invocations(id,source,instance_id,tool_name,timestamp,metadata) SELECT 'extra',source,instance_id,tool_name,timestamp,metadata FROM invocations"},
		{"extra desire", "INSERT INTO desires(id,source,session_id,tool_name,timestamp,error,metadata) SELECT 'extra',source,session_id,tool_name,timestamp,error,metadata FROM desires"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := recoveryDB(t)
			checkReceipt(t, failureEvent(), failureReply)
			evidenceSQL(t, db, tt.query)
			checkReceipt(t, failureEvent(), "")
		})
	}
}

func TestAgyRecoveryControls(t *testing.T) {
	db := recoveryDB(t)
	for _, bad := range []string{
		strings.Replace(agySuccess, `"private"`, `[{"a":1,"\u0061":2}]`, 1),
		strings.Replace(agySuccess, "command", "password", 1),
		strings.Replace(agySuccess, "private", "<redacted>", 1),
		strings.Replace(agySuccess, "private", `\ud800`, 1),
	} {
		checkReceipt(t, bad, "")
	}
	if err := os.WriteFile(configPath, []byte(`no_store = ["source:agy"]`), 0600); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, agySuccess, "")
	evidenceCounts(t, 0, 0)
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	key := agyRecoveryKey
	agyRecoveryKey = ""
	checkReceipt(t, agySuccess, successReply)
	agyRecoveryKey = key
	checkReceipt(t, agySuccess, "")
	evidenceSQL(t, db, "DELETE FROM invocations")
	checkReceipt(t, failureEvent(), failureReply)
	for _, changed := range []string{agySuccess, failureEvent() + "\n", strings.Replace(failureEvent(), "private", "changed", 1), strings.Replace(failureEvent(), "oops", " oops ", 1)} {
		checkReceipt(t, changed, "")
	}
	if err := os.WriteFile(configPath, []byte(`track_tools = ["Bash"]`), 0600); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, failureEvent(), "")
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, 0644); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, failureEvent(), "")
	if err := os.Chmod(key, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(key, bytes.Repeat([]byte{43}, 32), 0600); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, failureEvent(), "")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	checkReceipt(t, failureEvent(), "")
	evidenceCounts(t, 1, 1, 1, 0)
}

func TestAgyRecoveryRollback(t *testing.T) {
	for _, action := range []string{"SELECT RAISE(IGNORE)", "SELECT RAISE(ABORT,'stop')", "UPDATE invocations SET timestamp='other'"} {
		t.Run(action, func(t *testing.T) {
			db := recoveryDB(t)
			evidenceSQL(t, db, "CREATE TRIGGER interrupt BEFORE INSERT ON desires BEGIN "+action+"; END")
			checkReceipt(t, failureEvent(), "")
			evidenceCounts(t, 0, 0)
			evidenceSQL(t, db, "DROP TRIGGER interrupt")
			checkReceipt(t, failureEvent(), failureReply)
			evidenceCounts(t, 1, 1, 1, 0)
		})
	}
}

func TestAgyRecoveryCrash(t *testing.T) {
	if len(os.Args) >= 4 && os.Args[len(os.Args)-3] == "--crash-fixture" {
		dbPath, agyRecoveryKey = os.Args[len(os.Args)-2], os.Args[len(os.Args)-1]
		configPath = filepath.Join(filepath.Dir(dbPath), "config.toml")
		if err := sqlite.RegisterScalarFunction("interrupt_commit", 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
			os.Exit(73) // terminate inside SQLite, before COMMIT or Go cleanup
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
		checkReceipt(t, failureEvent(), "")
		t.Fatal("did not reach crash point")
	}
	db := recoveryDB(t)
	seed := strings.Replace(agySuccess, `"c"`, `"seed"`, 1)
	checkReceipt(t, seed, strings.Replace(successReply, `"c"`, `"seed"`, 1))
	evidenceSQL(t, db, "CREATE TRIGGER crash AFTER INSERT ON agy_completions BEGIN SELECT interrupt_commit(); END")
	cmd := exec.Command(os.Args[0], "-test.run=^TestAgyRecoveryCrash$", "--", "--crash-fixture", dbPath, agyRecoveryKey)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 73 {
		t.Fatalf("child %v: %s", err, output)
	}
	evidenceCounts(t, 1, 0, 1, 0)
	evidenceSQL(t, db, "DROP TRIGGER crash")
	checkReceipt(t, failureEvent(), failureReply)
	evidenceCounts(t, 2, 1, 2, 0)
}

func TestAgyRecoveryNoRepeatedDetection(t *testing.T) {
	db := recoveryDB(t)
	checkReceipt(t, failureEvent(), failureReply)
	checkReceipt(t, failureEvent(), failureReply)
	input := strings.NewReplacer(`"c"`, `"next"`, "private", "corrected").Replace(agySuccess)
	want := strings.Replace(successReply, `"c"`, `"next"`, 1)
	checkReceipt(t, input, want)
	evidenceCounts(t, 2, 1, 2, 1)
	var category string
	if err := db.QueryRow("SELECT category FROM desires").Scan(&category); err != nil || category != model.CategoryWrongArgument {
		t.Fatalf("recovered category %q: %v", category, err)
	}
	checkReceipt(t, failureEvent(), "")
	evidenceSQL(t, db, "CREATE TRIGGER stop BEFORE INSERT ON recoveries BEGIN SELECT RAISE(ABORT,'repeated recovery'); END")
	checkReceipt(t, input, want)
	evidenceCounts(t, 2, 1, 2, 1)

	// Lose the failure's signed rows and proof, leaving only the reference
	// from the corrected call's recovery.
	evidenceSQL(t, db, "DELETE FROM agy_completions WHERE call='c'")
	evidenceSQL(t, db, "DELETE FROM invocations WHERE json_extract(metadata,'$.tool_use_id')='c'")
	evidenceSQL(t, db, "DELETE FROM desires WHERE id IN (SELECT desire_id FROM recoveries)")
	evidenceCounts(t, 1, 0, 1, 1)
	assertRefusedRetries(t, db, failureEvent())
	evidenceSQL(t, db, "UPDATE recoveries SET desire_id=CAST(desire_id AS BLOB)")
	assertRefusedRetries(t, db, failureEvent())
}

func assertRefusedRetries(t *testing.T, db *sql.DB, input string) {
	t.Helper()
	// Pin one observer connection so data_version catches even a rewrite
	// that preserves all row counts.
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	version := func() int {
		var v int
		if err := conn.QueryRowContext(t.Context(), "PRAGMA data_version").Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := version()
	for _, retry := range []string{input, strings.Replace(input, "private", "different", 1)} {
		var out bytes.Buffer
		err := runAgyReceipt(strings.NewReader(retry), &out)
		if !errors.Is(err, errAgyReceipt) || ExitCode(err) == 0 || out.Len() != 0 {
			t.Errorf("retry output %q, error %v", out.String(), err)
		}
		if after := version(); before != after {
			t.Fatalf("retry wrote database %d -> %d", before, after)
		}
	}
}

func TestAgyRecoveryProofIdentity(t *testing.T) {
	for _, column := range []string{"version", "source", "session", "call"} {
		t.Run(column, func(t *testing.T) {
			db := recoveryDB(t)
			checkReceipt(t, agySuccess, successReply)
			evidenceSQL(t, db, "UPDATE agy_completions SET "+column+"=CAST("+column+" AS BLOB)")
			// The MAC still matches, but the storage class is wrong.
			assertRefusedRetries(t, db, agySuccess)
			evidenceSQL(t, db, "DELETE FROM invocations")
			assertRefusedRetries(t, db, agySuccess)
			next := strings.Replace(agySuccess, `"c"`, `"next"`, 1)
			want := strings.Replace(successReply, `"c"`, `"next"`, 1)
			checkReceipt(t, next, want)
			checkReceipt(t, next, want)
			evidenceCounts(t, 1, 0, 2, 0)
		})
	}
	t.Run("duplicate", func(t *testing.T) {
		db := recoveryDB(t)
		checkReceipt(t, agySuccess, successReply)
		evidenceSQL(t, db, `INSERT INTO agy_completions
 SELECT version,source,session,CAST(call AS BLOB),tag FROM agy_completions`)
		assertRefusedRetries(t, db, agySuccess)
	})
}

func TestAgyRecoverySurvivingRowIdentity(t *testing.T) {
	for _, table := range []struct{ name, other, session string }{
		{"invocations", "desires", "instance_id"},
		{"desires", "invocations", "session_id"},
	} {
		for _, change := range []string{
			"id=CAST(id AS BLOB), metadata='{}'",
			"id='other', source=CAST(source AS BLOB)",
			"id='other', " + table.session + "=CAST(" + table.session + " AS BLOB)",
		} {
			t.Run(table.name+"/"+change, func(t *testing.T) {
				db := recoveryDB(t)
				checkReceipt(t, failureEvent(), failureReply)
				evidenceSQL(t, db, "DELETE FROM agy_completions")
				evidenceSQL(t, db, "DELETE FROM "+table.other)
				evidenceSQL(t, db, "UPDATE "+table.name+" SET "+change)
				assertRefusedRetries(t, db, failureEvent())
			})
		}
	}
}

func TestAgyRecoveryCompanionPolicy(t *testing.T) {
	recoveryDB(t)
	t.Setenv("DP_AGENT", "first")
	checkReceipt(t, agySuccess, successReply)
	t.Setenv("DP_AGENT", "second")
	checkReceipt(t, agySuccess, "")
	t.Setenv("DP_AGENT", "first")
	checkReceipt(t, agySuccess, successReply)
	evidenceCounts(t, 1, 0, 1, 0)
}

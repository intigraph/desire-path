package cli

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/scbrown/desire-path/internal/model"
	"github.com/scbrown/desire-path/internal/server"
	"github.com/scbrown/desire-path/internal/store"
)

// spoolEnvForTest turns the spool on. No drain process starts: the test calls
// drainSpool itself, and starts counts how often a hook asked for one.
func spoolEnvForTest(t *testing.T) (codexPayload string, starts *int) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	codexPayload = codexHookEnv(t)
	if rel, err := filepath.Rel(os.TempDir(), spoolPath()); err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("spool escaped temporary directory: %s", spoolPath())
	}
	t.Setenv("DP_HOOK_SPOOL", "1")
	t.Setenv("DP_HOOK_TIME_LIMIT", "30s")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	starts = new(int)
	old := startDrain
	startDrain = func() { *starts++ }
	t.Cleanup(func() { startDrain = old })
	return codexPayload, starts
}

func failedClaudeCall(id string) string {
	return `{"hook_event_name":"PostToolUseFailure","session_id":"s1","tool_name":"Read","tool_use_id":"` + id + `","tool_input":{"file_path":"/x"},"error":"no such file"}`
}

func rowsOf(t *testing.T) ([]model.Invocation, []model.Desire) {
	t.Helper()
	s, err := store.New(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	inv, err := s.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil {
		t.Fatal(err)
	}
	des, err := s.ListDesires(context.Background(), store.ListOpts{})
	if err != nil {
		t.Fatal(err)
	}
	return inv, des
}

func drainNow(t *testing.T) (int, error) {
	t.Helper()
	var stderr bytes.Buffer
	n, err := drainSpool(&stderr, 0)
	if stderr.Len() > 0 {
		t.Logf("drain: %s", stderr.String())
	}
	return n, err
}

func waiting(t *testing.T) SpoolStats {
	t.Helper()
	st, err := readSpool(spoolPath())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

// The hook leaves the store alone and puts the call down for the owner only.
// The drain stores it with the time of the call.
func TestSpooledCallIsStoredByTheDrain(t *testing.T) {
	_, starts := spoolEnvForTest(t)
	before := time.Now()
	out, err := runIngestHook(t, "claude-code", failedClaudeCall("t1"))
	after := time.Now()
	if err != nil || out != "" {
		t.Fatalf("err=%v stdout=%q", err, out)
	}
	if inv, _ := rowsOf(t); len(inv) != 0 {
		t.Fatalf("the hook wrote %d rows itself", len(inv))
	}
	st := waiting(t)
	if st.Waiting != 1 || *starts != 1 {
		t.Fatalf("waiting %d, drains asked for %d", st.Waiting, *starts)
	}
	for path, want := range map[string]os.FileMode{spoolPath(): 0o700, filepath.Join(spoolPath(), st.names[0]): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v (%v)", path, info.Mode().Perm(), want, err)
		}
	}
	time.Sleep(20 * time.Millisecond)
	if n, err := drainNow(t); n != 1 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
	inv, des := rowsOf(t)
	if len(inv) != 1 || len(des) != 1 || waiting(t).Waiting != 0 {
		t.Fatalf("rows %d, desires %d, waiting %d", len(inv), len(des), waiting(t).Waiting)
	}
	if at := inv[0].Timestamp; at.Before(before.Add(-time.Second)) || at.After(after) {
		t.Errorf("the row has the time %v, the call was between %v and %v", at, before, after)
	}
	if hookMisses(t).Total != 0 {
		t.Errorf("misses = %+v", hookMisses(t))
	}
}

func TestSpooledCodexCallIsStoredByTheDrain(t *testing.T) {
	payload, _ := spoolEnvForTest(t)
	if _, err := runIngestHook(t, "codex", payload); err != nil {
		t.Fatal(err)
	}
	if n, err := drainNow(t); n != 1 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
	inv, des := rowsOf(t)
	if len(inv) != 1 || !inv[0].IsError || len(des) != 1 {
		t.Fatalf("rows %+v, desires %d", inv, len(des))
	}
}

// While another process holds the store locked, the hook returns at once, and
// no call is lost.
func TestSpoolLosesNoCallToALockedStore(t *testing.T) {
	spoolEnvForTest(t)
	rowsOf(t) // makes the store
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	var slowest time.Duration
	const calls = 20
	for i := range calls {
		started := time.Now()
		if _, err := runIngestHook(t, "claude-code", failedClaudeCall(fmt.Sprint("t", i))); err != nil {
			t.Fatal(err)
		}
		slowest = max(slowest, time.Since(started))
	}
	if slowest > 100*time.Millisecond+hookTestMargin {
		t.Errorf("a hook took %v while the store was locked", slowest)
	}
	if st := waiting(t); st.Waiting != calls {
		t.Fatalf("waiting = %d", st.Waiting)
	}
	if _, err := db.Exec("COMMIT"); err != nil {
		t.Fatal(err)
	}
	if n, err := drainNow(t); n != calls || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
	if inv, des := rowsOf(t); len(inv) != calls || len(des) != calls || hookMisses(t).Total != 0 {
		t.Fatalf("rows %d, desires %d, misses %+v", len(inv), len(des), hookMisses(t))
	}
}

// A drain that ends between storing a call and removing its file, at whatever
// row, leaves nothing twice and nothing out when the next one repeats the call.
func TestARepeatedCallIsNotStoredTwice(t *testing.T) {
	for _, cut := range []string{"after all rows", "after the invocation"} {
		t.Run(cut, func(t *testing.T) {
			spoolEnvForTest(t)
			if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t1")); err != nil {
				t.Fatal(err)
			}
			name := filepath.Join(spoolPath(), waiting(t).names[0])
			file, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := drainNow(t); err != nil {
				t.Fatal(err)
			}
			if cut == "after the invocation" {
				db, err := sql.Open("sqlite", dbPath)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec("DELETE FROM desires"); err != nil {
					t.Fatal(err)
				}
				db.Close()
			}
			if err := os.WriteFile(name, file, 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := drainNow(t); err != nil {
				t.Fatal(err)
			}
			if inv, des := rowsOf(t); len(inv) != 1 || len(des) != 1 || waiting(t).Waiting != 0 {
				t.Fatalf("rows %d, desires %d, waiting %d", len(inv), len(des), waiting(t).Waiting)
			}
		})
	}
}

// Fifty hooks at once, with drains running at the same time.
func TestManyHooksAndDrainsAtOnce(t *testing.T) {
	spoolEnvForTest(t)
	rowsOf(t)
	startDrain = func() {}
	var wg sync.WaitGroup
	errs := make(chan error, 60)
	for i := range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- spoolCall([]byte(failedClaudeCall(fmt.Sprint("t", i))), "claude-code")
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := drainSpool(os.Stderr, 0)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := drainNow(t); err != nil {
		t.Fatal(err)
	}
	if inv, des := rowsOf(t); len(inv) != 50 || len(des) != 50 {
		t.Fatalf("rows %d, desires %d", len(inv), len(des))
	}
}

// A file that holds no call is counted and removed; the calls behind it go on.
func TestABrokenWaitingCallHoldsNothingUp(t *testing.T) {
	spoolEnvForTest(t)
	if err := os.MkdirAll(spoolPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"0-a": "{half a", "0-b": `{"id":"x","source":"claude-code","raw":"bm8ganNvbg=="}`} {
		if err := os.WriteFile(filepath.Join(spoolPath(), name+spoolSuffix), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t1")); err != nil {
		t.Fatal(err)
	}
	if n, err := drainNow(t); n != 1 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
	if st := hookMisses(t); waiting(t).Waiting != 0 || st.ByReason[missPayloadInvalid] != 2 {
		t.Fatalf("waiting %d, misses %+v", waiting(t).Waiting, st)
	}
}

// Calls stay while the store cannot be opened, and are given up after a day.
func TestCallsWaitForAStoreThatCannotBeOpened(t *testing.T) {
	spoolEnvForTest(t)
	good := dbPath
	if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t1")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{good, good + "-wal", good + "-shm"} {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(good, 0o700); err != nil { // a folder where the store should be
		t.Fatal(err)
	}
	if _, err := drainNow(t); err == nil || waiting(t).Waiting != 1 {
		t.Fatalf("err %v, waiting %d", err, waiting(t).Waiting)
	}
	old := fmt.Sprintf("%020d-old%s", time.Now().Add(-25*time.Hour).UnixNano(), spoolSuffix)
	if err := os.WriteFile(filepath.Join(spoolPath(), old), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = drainNow(t)
	if st := hookMisses(t); waiting(t).Waiting != 1 || st.ByReason[missStoreUnavailable] != 1 {
		t.Fatalf("waiting %d, misses %+v", waiting(t).Waiting, st)
	}
	if err := os.Remove(good); err != nil {
		t.Fatal(err)
	}
	if n, err := drainNow(t); n != 1 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
}

// Each call is stored with the variables of its own hook, not of the drain.
func TestAWaitingCallKeepsItsOwnEnvironment(t *testing.T) {
	spoolEnvForTest(t)
	for _, agent := range []string{"first", "", "third"} {
		t.Setenv("DP_AGENT", agent)
		if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t-"+agent)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("DP_AGENT", "the-drain")
	if n, err := drainNow(t); n != 3 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
	inv, _ := rowsOf(t)
	got := map[string]string{}
	for _, row := range inv {
		var meta map[string]any
		if err := json.Unmarshal(row.Metadata, &meta); err != nil {
			t.Fatal(err)
		}
		got[fmt.Sprint(meta["tool_use_id"])] = fmt.Sprint(meta["job_agent"])
	}
	if got["t-first"] != "first" || got["t-"] != "<nil>" || got["t-third"] != "third" {
		t.Errorf("agents of the rows: %v", got)
	}
}

func TestStatsNamesWaitingCalls(t *testing.T) {
	var out bytes.Buffer
	printSpoolText(&out, SpoolStats{})
	if out.Len() != 0 {
		t.Errorf("nothing waits, and it says %q", out.String())
	}
	printSpoolText(&out, SpoolStats{Waiting: 7, OldestSeconds: 90})
	if !strings.Contains(out.String(), "7 (oldest 90 s") {
		t.Errorf("it says %q", out.String())
	}
}

// Calls that keep coming do not keep one drain alive for ever.
func TestADrainEndsWhileCallsKeepComing(t *testing.T) {
	spoolEnvForTest(t)
	old := drainMaxLinger
	drainMaxLinger = 300 * time.Millisecond
	t.Cleanup(func() { drainMaxLinger = old })
	if err := spoolCall([]byte(failedClaudeCall("t0")), "claude-code"); err != nil {
		t.Fatal(err)
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 1; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(150 * time.Millisecond):
				_ = spoolCall([]byte(failedClaudeCall(fmt.Sprint("t", i))), "claude-code")
			}
		}
	}()
	ended := make(chan error, 1)
	go func() { _, err := drainSpool(os.Stderr, time.Hour); ended <- err }()
	select {
	case err := <-ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Error("the drain did not end")
	}
	close(stop)
	<-done
}

// The file of a hook that ended while it wrote is private text too: it does
// not stay. One that is being written now does.
func TestTheDrainRemovesHalfWrittenCalls(t *testing.T) {
	spoolEnvForTest(t)
	if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t1")); err != nil {
		t.Fatal(err)
	}
	old, fresh := filepath.Join(spoolPath(), "1-old"+spoolNew), filepath.Join(spoolPath(), "2-fresh"+spoolNew)
	for _, f := range []string{old, fresh} {
		if err := os.WriteFile(f, []byte("{half"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	recent := time.Now().Add(-30 * time.Minute)
	if err := os.Chtimes(fresh, recent, recent); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	if n, err := drainNow(t); n != 1 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the half written file is still there: %v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Errorf("a file that is being written was removed: %v", err)
	}
}

// A folder that was there before with wider rights is made private; a link to
// another place is not used.
func TestTheSpoolFolderIsMadePrivate(t *testing.T) {
	spoolEnvForTest(t)
	if err := os.Mkdir(spoolPath(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := spoolCall([]byte(failedClaudeCall("t1")), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(spoolPath()); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("mode %v, %v", info.Mode().Perm(), err)
	}
	if err := os.RemoveAll(spoolPath()); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	spoolSymlink(t, other, spoolPath())
	if err := spoolCall([]byte(failedClaudeCall("t2")), "claude-code"); err == nil {
		t.Error("the call was put down behind a link")
	}
	if left, _ := os.ReadDir(other); len(left) != 0 {
		t.Errorf("%d files behind the link", len(left))
	}
}

// Calls that the store refuses for good stay for a later try, and the calls
// behind them are stored.
func TestRefusedCallsHoldNothingUp(t *testing.T) {
	spoolEnvForTest(t)
	rowsOf(t)
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TRIGGER refuse BEFORE INSERT ON invocations WHEN NEW.metadata LIKE '%refused%' BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"refused1", "refused2", "refused3", "refused4", "good"} {
		if _, err := runIngestHook(t, "claude-code", failedClaudeCall(id)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := drainNow(t); n != 1 || err == nil {
		t.Errorf("drained %d, %v", n, err)
	}
	if inv, _ := rowsOf(t); len(inv) != 1 || waiting(t).Waiting != 4 {
		t.Errorf("rows %d, waiting %d", len(inv), waiting(t).Waiting)
	}
}

// A call that a remote store has already is not taken for a failure either.
func TestARepeatedCallToARemoteStore(t *testing.T) {
	spoolEnvForTest(t)
	kept, err := store.New(filepath.Join(t.TempDir(), "server.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer kept.Close()
	srv := httptest.NewServer(server.New(kept).Handler())
	defer srv.Close()
	oldMode, oldURL := storeMode, remoteURL
	storeMode, remoteURL = "remote", srv.URL
	t.Cleanup(func() { storeMode, remoteURL = oldMode, oldURL })
	if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t1")); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(spoolPath(), waiting(t).names[0])
	file, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := os.WriteFile(name, file, 0o600); err != nil {
			t.Fatal(err)
		}
		if n, err := drainNow(t); n != 1 || err != nil {
			t.Fatalf("drained %d, %v", n, err)
		}
	}
	inv, err := kept.ListInvocations(context.Background(), store.InvocationOpts{})
	if err != nil {
		t.Fatal(err)
	}
	des, err := kept.ListDesires(context.Background(), store.ListOpts{})
	if err != nil || len(inv) != 1 || len(des) != 1 || waiting(t).Waiting != 0 {
		t.Fatalf("rows %d, desires %d, waiting %d, %v", len(inv), len(des), waiting(t).Waiting, err)
	}
}

// A full folder refuses a new call and counts it; what waits stays. The limit
// counts the files as they are written, also one that is not complete.
func TestSpoolPartialByteLimit(t *testing.T) {
	spoolEnvForTest(t)
	old := spoolMaxBytes
	t.Cleanup(func() { spoolMaxBytes = old })
	if err := makePrivateDir(spoolPath()); err != nil {
		t.Fatal(err)
	}
	var partialBytes int64
	for _, name := range []string{"first", "second", "third"} {
		if err := writeNew(filepath.Join(spoolPath(), name+spoolNew), []byte(name)); err != nil {
			t.Fatal(err)
		}
		partialBytes += int64(len(name))
	}
	// Fix the timestamp so fractional seconds cannot vary the encoded length.
	call := spooledCall{ID: "incoming", Source: "claude-code", At: time.Now().UTC(), Raw: []byte(failedClaudeCall("incoming"))}
	data, err := json.Marshal(call)
	if err != nil {
		t.Fatal(err)
	}
	limit := partialBytes + int64(len(data))
	spoolMaxBytes = limit - 1
	if err := enqueueCall(call); err == nil || classifyHookErr(err) != missSpoolFull {
		t.Fatalf("one byte over limit: %v", err)
	}
	if st := waiting(t); st.Waiting != 0 || st.bytes != partialBytes {
		t.Fatalf("after refusal: %+v", st)
	}
	spoolMaxBytes = limit
	if err := enqueueCall(call); err != nil {
		t.Fatalf("exact fit: %v", err)
	}
	if st := waiting(t); st.Waiting != 1 || st.bytes != limit {
		t.Fatalf("after exact fit: %+v", st)
	}
}

func TestAFullSpoolRefusesAndCounts(t *testing.T) {
	spoolEnvForTest(t)
	oldFiles, oldBytes := spoolMaxFiles, spoolMaxBytes
	t.Cleanup(func() { spoolMaxFiles, spoolMaxBytes = oldFiles, oldBytes })
	put := func() {
		t.Helper()
		if _, err := runIngestHook(t, "claude-code", failedClaudeCall("t")); err != nil {
			t.Fatalf("the hook must let the call pass: %v", err)
		}
	}
	put()
	info, err := os.Stat(filepath.Join(spoolPath(), waiting(t).names[0]))
	if err != nil {
		t.Fatal(err)
	}
	size := info.Size()
	spoolMaxBytes = 2*size + size/2
	put()
	put()
	if n := waiting(t).Waiting; n != 2 || hookMisses(t).ByReason[missSpoolFull] != 1 {
		t.Fatalf("size limit: waiting %d, misses %+v", n, hookMisses(t))
	}
	spoolMaxBytes = 3*size + size/2
	half := filepath.Join(spoolPath(), "9-half"+spoolNew)
	if err := os.WriteFile(half, make([]byte, size), 0o600); err != nil {
		t.Fatal(err)
	}
	put()
	if n := waiting(t).Waiting; n != 2 || hookMisses(t).ByReason[missSpoolFull] != 2 {
		t.Fatalf("half written file: waiting %d, misses %+v", n, hookMisses(t))
	}
	spoolMaxFiles, spoolMaxBytes = 3, oldBytes
	put()
	if n := waiting(t).Waiting; n != 3 || hookMisses(t).ByReason[missSpoolFull] != 2 {
		t.Fatalf("partial file used a call slot: waiting %d, misses %+v", n, hookMisses(t))
	}
	put()
	if n := waiting(t).Waiting; n != 3 || hookMisses(t).ByReason[missSpoolFull] != 3 {
		t.Fatalf("number limit: waiting %d, misses %+v", n, hookMisses(t))
	}
	if n, err := drainNow(t); n != 3 || err != nil {
		t.Fatalf("drained %d, %v", n, err)
	}
}

func spoolSymlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if symlinkPrivilegeMissing(err) {
			t.Skip("creating symlinks requires Windows Developer Mode or privilege")
		}
		t.Fatal(err)
	}
}

// The drain does not follow a link in place of the folder either.
func TestTheDrainRefusesALinkedSpool(t *testing.T) {
	spoolEnvForTest(t)
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "1-x"+spoolSuffix), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	spoolSymlink(t, other, spoolPath())
	if n, err := drainNow(t); n != 0 || err == nil {
		t.Errorf("drained %d, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(other, "1-x"+spoolSuffix)); err != nil {
		t.Errorf("a file behind the link is gone: %v", err)
	}
}

func TestTheDrainRefusesALinkedCall(t *testing.T) {
	spoolEnvForTest(t)
	if err := spoolCall([]byte(failedClaudeCall("linked")), "claude-code"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(spoolPath(), waiting(t).names[0])
	target := filepath.Join(t.TempDir(), "target")
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	spoolSymlink(t, target, path)
	if err := spoolCall([]byte(failedClaudeCall("regular")), "claude-code"); err != nil {
		t.Fatal(err)
	}
	if n, err := drainNow(t); n != 1 || err == nil {
		t.Errorf("drained %d, %v, want one regular call and a link error", n, err)
	}
	if inv, _ := rowsOf(t); len(inv) != 1 {
		t.Errorf("stored %d calls, want 1", len(inv))
	}
	if _, err := os.Lstat(path); err != nil {
		t.Errorf("refused link removed: %v", err)
	}
}

type replacingStore struct {
	store.Store
	replace func()
	outcome string
}

func (s replacingStore) RecordInvocation(ctx context.Context, inv model.Invocation) error {
	s.replace()
	switch s.outcome {
	case "panic":
		panic("interrupted write")
	case "expired", "retry":
		return fmt.Errorf("store unavailable")
	}
	return s.Store.RecordInvocation(ctx, inv)
}

func TestDrainReplacementDuringStore(t *testing.T) {
	for _, outcome := range []string{"stored", "panic", "expired", "retry"} {
		t.Run(outcome, func(t *testing.T) {
			spoolEnvForTest(t)
			at := time.Now()
			if outcome == "expired" {
				at = at.Add(-spoolMaxAge - time.Hour)
			}
			call := func(id string) spooledCall {
				return spooledCall{ID: id, At: at, Source: "claude-code", Raw: []byte(failedClaudeCall(id))}
			}
			a := call(uuid.NewString())
			if err := enqueueCall(a); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(spoolPath(), waiting(t).names[0])
			b, err := json.Marshal(call("B"))
			if err != nil {
				t.Fatal(err)
			}
			replace := func() {
				tmp := filepath.Join(spoolPath(), "replacement.new")
				if err := writeNew(tmp, b); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(tmp, path); err != nil {
					t.Fatal(err)
				}
			}
			s, err := store.New(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			src, err := drainOne(&bytes.Buffer{}, replacingStore{s, replace, outcome}, path)
			if (err != nil) != (outcome == "retry") || (src != "") != (outcome == "stored") {
				t.Fatalf("source %q, error %v", src, err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, b) {
				t.Fatalf("replacement lost: %v", err)
			}
			if outcome == "stored" {
				if inv, _ := rowsOf(t); len(inv) != 1 || inv[0].ID != a.ID {
					t.Fatal("expected only A stored")
				}
			}
			if err := enqueueCall(call("ordinary")); err != nil {
				t.Fatal(err)
			}
			want := 2
			if outcome == "retry" {
				want++
			}
			if n, err := drainNow(t); n != want || err != nil || waiting(t).Waiting != 0 {
				t.Fatalf("drained %d, err %v", n, err)
			}
		})
	}
}

func TestDrainLiveClaimReplacement(t *testing.T) {
	for _, outcome := range []string{"stored", "panic", "expired"} {
		t.Run(outcome, func(t *testing.T) {
			spoolEnvForTest(t)
			a := spooledCall{ID: uuid.NewString(), Source: "claude-code", At: time.Now(), Raw: []byte(failedClaudeCall("A"))}
			if outcome == "expired" {
				a.At = a.At.Add(-spoolMaxAge - time.Hour)
			}
			if err := enqueueCall(a); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(spoolPath(), waiting(t).names[0])
			bID := uuid.NewString()
			b, err := json.Marshal(spooledCall{ID: bID, Source: "claude-code", At: time.Now(), Raw: []byte(failedClaudeCall("B"))})
			if err != nil {
				t.Fatal(err)
			}
			replace := func() {
				names := waiting(t).names
				if len(names) != 1 || filepath.Join(spoolPath(), names[0]) == path {
					t.Fatalf("expected one live claim, got %v", names)
				}
				tmp := filepath.Join(spoolPath(), "replacement.new")
				if err := writeNew(tmp, b); err != nil {
					t.Fatal(err)
				}
				claim := filepath.Join(spoolPath(), names[0])
				if runtime.GOOS == "windows" {
					// Windows may refuse to overwrite an open destination.
					if err := os.Rename(claim, filepath.Join(t.TempDir(), "original")); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Rename(tmp, claim); err != nil {
					t.Fatal(err)
				}
			}
			s, err := store.New(dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			src, err := drainOne(&bytes.Buffer{}, replacingStore{s, replace, outcome}, path)
			if err != nil || (src != "") != (outcome == "stored") {
				t.Fatalf("source %q, error %v", src, err)
			}
			names := waiting(t).names
			if len(names) != 1 {
				t.Fatalf("expected B waiting after cleanup, got %v", names)
			}
			if got, err := os.ReadFile(filepath.Join(spoolPath(), names[0])); err != nil || !bytes.Equal(got, b) {
				t.Fatalf("replacement changed: %v", err)
			}
			if n, err := drainNow(t); err != nil || n != 1 || waiting(t).Waiting != 0 {
				t.Fatalf("drained %d, err %v", n, err)
			}
			counts := map[string]int{}
			inv, _ := rowsOf(t)
			for _, row := range inv {
				counts[row.ID]++
			}
			wantA := 0
			if outcome == "stored" {
				wantA = 1
			}
			if counts[a.ID] != wantA || counts[bID] != 1 || len(inv) != wantA+1 {
				t.Fatalf("unexpected stored calls %v", counts)
			}
		})
	}
}

func TestDrainInterruptedRetirement(t *testing.T) {
	spoolEnvForTest(t)
	if err := spoolCall([]byte(failedClaudeCall("interrupted")), "claude-code"); err != nil {
		t.Fatal(err)
	}
	before := waiting(t)
	path := filepath.Join(spoolPath(), before.names[0])
	if err := os.Rename(path, freshSpoolName(path, spoolRetired)); err != nil {
		t.Fatal(err)
	}
	if st := waiting(t); st.Waiting != 1 || st.bytes != before.bytes {
		t.Fatalf("interrupted cleanup changed accounting: %+v", st)
	}
	if n, err := drainNow(t); err != nil || n != 1 || waiting(t).Waiting != 0 {
		t.Fatalf("drained %d, err %v", n, err)
	}
}

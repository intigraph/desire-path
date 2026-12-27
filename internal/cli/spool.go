package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/scbrown/desire-path/internal/config"
	"github.com/scbrown/desire-path/internal/ingest"
	"github.com/scbrown/desire-path/internal/source"
	"github.com/scbrown/desire-path/internal/store"
	"github.com/spf13/cobra"
)

// With hook_spool on, a tool-call hook only puts the call down as one private
// file and returns. A process of its own, dp drain, then does the slow part:
// it redacts the calls and writes them to the store. A slow or locked store
// can then delay a record, but not lose it, and the hook does not wait for it.
//
// A waiting file holds the call as the harness gave it, before redaction. The
// folder and its files are for the owner alone, and a file is removed as soon
// as its call is stored.

const (
	spoolDir      = "hook-spool"
	spoolSuffix   = ".call"
	spoolRetired  = ".retired" // drain-only, recoverable after interruption
	spoolNew      = ".new"     // still being written
	spoolLockFile = "drain.lock"
	// A call that cannot be stored for this long is given up and counted.
	spoolMaxAge = 24 * time.Hour
)

var (
	// drainLinger is how long a drain waits for more calls before it ends. It
	// saves starting a process for every call of a busy agent.
	drainLinger = 3 * time.Second
	// drainMaxLinger ends the waiting even when calls keep coming. The totals
	// are pushed when a drain ends, and after an upgrade the next one runs the
	// new program.
	drainMaxLinger = time.Minute
	// Above either limit a new call is missed, so that a store that stays
	// unusable cannot fill the disk. Partial writes count only toward bytes.
	spoolMaxFiles       = 20000
	spoolMaxBytes int64 = 512 << 20
	// startDrain starts the drain process. Tests replace it.
	startDrain = startDrainProcess
	// Tests can replace an entry between inspection and open.
	openWaitingCall = openSpoolFile
)

// spoolEnv are the variables of the hook process that belong to its call. The
// drain runs in the environment of some other call and must not use that.
var spoolEnv = []string{"DP_AGENT", "DP_QUIPU_REVIEW", "DP_QUIPU_HTTP_HOSTS", "QUIPU_SERVER"}

// spooledCall is one waiting tool call.
type spooledCall struct {
	ID     string            `json:"id"` // of the invocation row
	Source string            `json:"source"`
	At     time.Time         `json:"at"`
	Env    map[string]string `json:"env,omitempty"`
	Raw    []byte            `json:"raw"`
}

func spoolPath() string { return filepath.Join(filepath.Dir(dbPath), spoolDir) }

// spoolOn is DP_HOOK_SPOOL, else the hook_spool config key, else off.
func spoolOn() bool {
	if v := os.Getenv("DP_HOOK_SPOOL"); v != "" {
		return v == "1" || v == "true"
	}
	cfg, err := config.LoadFrom(configPath)
	return err == nil && cfg.HookSpool
}

func spoolEnvNames(cfg *config.Config) []string {
	names := append([]string{}, spoolEnv...)
	agent, task := "DP_AGENT", "DP_TASK"
	if cfg != nil && cfg.EntityUse != nil {
		if cfg.EntityUse.AgentEnv != "" {
			agent = cfg.EntityUse.AgentEnv
		}
		if cfg.EntityUse.TaskEnv != "" {
			task = cfg.EntityUse.TaskEnv
		}
	}
	return append(names, agent, task)
}

// spoolCall puts one call down and sees to it that a drain runs.
func spoolCall(raw []byte, sourceName string) error {
	cfg, _ := config.LoadFrom(configPath)
	call := spooledCall{ID: uuid.New().String(), Source: sourceName, At: time.Now(), Env: map[string]string{}, Raw: raw}
	for _, name := range spoolEnvNames(cfg) {
		if v := os.Getenv(name); v != "" {
			call.Env[name] = v
		}
	}
	return enqueueCall(call)
}

func enqueueCall(call spooledCall) error {
	dir := spoolPath()
	if err := makePrivateDir(dir); err != nil {
		return missed(missSpoolUnavailable, err)
	}
	data, err := json.Marshal(call)
	if err != nil {
		return missed(missSpoolUnavailable, err)
	}
	st, err := readSpool(dir)
	if err != nil {
		return missed(missSpoolUnavailable, err)
	}
	if st.Waiting >= spoolMaxFiles || st.bytes+int64(len(data)) > spoolMaxBytes {
		startDrain()
		return missed(missSpoolFull, fmt.Errorf("%d calls (%d bytes) already wait in %s", st.Waiting, st.bytes, dir))
	}
	// The name sorts by time. The file gets it only once it is complete, so a
	// drain never reads half a call.
	name := filepath.Join(dir, fmt.Sprintf("%020d-%s", call.At.UnixNano(), call.ID))
	if err := writeNew(name+spoolNew, data); err != nil {
		_ = os.Remove(name + spoolNew)
		return missed(missSpoolUnavailable, err)
	}
	if err := os.Rename(name+spoolNew, name+spoolSuffix); err != nil {
		_ = os.Remove(name + spoolNew)
		return missed(missSpoolUnavailable, err)
	}
	startDrain()
	return nil
}

// makePrivateDir makes dir for the owner alone, also when it was there before
// with wider rights.
func makePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Close())
}

// SpoolStats is what dp stats reports about calls that wait for the drain.
type SpoolStats struct {
	Waiting       int     `json:"waiting"`
	OldestSeconds float64 `json:"oldest_seconds"`
	bytes         int64
	names         []string // oldest first
}

// readSpool lists the waiting calls. A missing folder is none.
func readSpool(dir string) (SpoolStats, error) {
	var st SpoolStats
	entries, err := os.ReadDir(dir) // sorted by name, so by time
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	for _, e := range entries {
		complete := strings.HasSuffix(e.Name(), spoolSuffix) || strings.HasSuffix(e.Name(), spoolRetired)
		if !complete && !strings.HasSuffix(e.Name(), spoolNew) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // stored meanwhile
		}
		st.bytes += info.Size()
		if !complete {
			continue
		}
		if st.Waiting == 0 {
			st.OldestSeconds = max(0, time.Since(info.ModTime()).Seconds())
		}
		st.Waiting++
		st.names = append(st.names, e.Name())
	}
	return st, nil
}

func printSpoolText(w io.Writer, st SpoolStats) {
	if st.Waiting > 0 {
		fmt.Fprintf(w, "\nCalls waiting to be stored: %d (oldest %.0f s; dp drain stores them now)\n", st.Waiting, st.OldestSeconds)
	}
}

// openDrainLock returns the held lock, or nil when a drain runs already.
func openDrainLock() (*os.File, error) {
	if err := makePrivateDir(spoolPath()); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(spoolPath(), spoolLockFile), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	held, err := lockFile(f)
	if err != nil || !held {
		f.Close()
		return nil, err
	}
	return f, nil
}

// startDrainProcess starts dp drain unless one runs. Best effort: a call that
// was put down is stored by the drain that a later call starts.
func startDrainProcess() {
	lock, err := openDrainLock()
	if err != nil || lock == nil {
		return
	}
	lock.Close() // the new process takes it itself; of two, one ends at once
	exe, err := os.Executable()
	if err != nil {
		return
	}
	cmd := exec.Command(exe, "drain", "--linger", "--db", dbPath)
	detach(cmd)
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// drainSpool stores the waiting calls, oldest first, until none is left. It
// returns at once when another drain runs.
func drainSpool(stderr io.Writer, linger time.Duration) (stored int, err error) {
	if _, err := os.Stat(spoolPath()); errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	for {
		lock, err := openDrainLock()
		if err != nil || lock == nil {
			return stored, err
		}
		n, err := drainLocked(stderr, linger)
		lock.Close()
		stored += n
		if err != nil {
			return stored, err
		}
		// A hook that came while the lock was still held started no drain.
		if st, err := readSpool(spoolPath()); err != nil || st.Waiting == 0 {
			return stored, err
		}
	}
}

func drainLocked(stderr io.Writer, linger time.Duration) (stored int, err error) {
	var s store.Store
	touched := map[string]time.Time{}
	defer func() {
		if s == nil {
			return
		}
		for name, started := range touched {
			reportMetrics(s, name, started, 0)
		}
		s.Close()
	}()
	removeCutOff(stderr)
	begun := time.Now()
	idle := begun
	for {
		st, err := readSpool(spoolPath())
		if err != nil {
			return stored, err
		}
		if st.Waiting == 0 {
			if time.Since(idle) >= linger || time.Since(begun) >= drainMaxLinger {
				return stored, nil
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if s == nil {
			// No hook waits for this process, so it may migrate the store.
			if s, err = openStore(); err != nil {
				s = nil
				giveUpOld(stderr, st.names)
				return stored, fmt.Errorf("open store: %w", err)
			}
		}
		failed := 0
		var last error
		for _, name := range st.names {
			started := time.Now()
			src, err := drainOne(stderr, s, filepath.Join(spoolPath(), name))
			if err != nil {
				last = err
				// Calls that cannot be stored do not hold up the others, but a
				// store that nobody can reach now is left alone.
				if failed++; failed >= 3 && storeAway(err) {
					break
				}
				continue
			}
			failed = 0
			if src != "" {
				stored++
				if _, ok := touched[src]; !ok {
					touched[src] = started
				}
			}
		}
		if last != nil {
			return stored, last
		}
		idle = time.Now()
	}
}

// storeAway tells a store that takes no call at the moment from a call that the
// store refuses.
func storeAway(err error) bool {
	switch classifyHookErr(err) {
	case missStoreBusy, missRemoteUnreachable, missTimeout:
		return true
	}
	return false
}

func freshSpoolName(path, suffix string) string {
	stamp, _, _ := strings.Cut(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), "-")
	return filepath.Join(filepath.Dir(path), stamp+"-"+uuid.NewString()+suffix)
}

// retireClaim atomically detaches the current entry before inspecting it.
// Only the sole drain uses retired names. Never check then unlink a live
// queue name. If interrupted, readSpool still counts and retries the file.
func retireClaim(claim string, opened os.FileInfo) error {
	retired := freshSpoolName(claim, spoolRetired)
	if err := os.Rename(claim, retired); err != nil {
		return err
	}
	info, err := os.Lstat(retired)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !os.SameFile(opened, info) {
		// A new arrival may already occupy claim. Give the replacement
		// its own name instead of renaming it back over that arrival.
		return os.Rename(retired, freshSpoolName(claim, spoolSuffix))
	}
	return os.Remove(retired)
}

// drainOne pins the opened file through storage and cleanup so its identity
// cannot be reused. A retry leaves the claim in the queue.
func drainOne(stderr io.Writer, s store.Store, path string) (sourceName string, err error) {
	entry, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !entry.Mode().IsRegular() {
		return "", fmt.Errorf("waiting call %s is not a regular file", path)
	}
	// Windows loads file IDs lazily. Resolve the ID before the open can race.
	if runtime.GOOS == "windows" && !os.SameFile(entry, entry) {
		return "", fmt.Errorf("cannot identify waiting call %s", path)
	}
	f, err := openWaitingCall(path)
	if err != nil {
		return "", err
	}
	defer f.Close() // read-only
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(entry, opened) {
		return "", fmt.Errorf("waiting call %s changed while opening", path)
	}

	claim := freshSpoolName(path, spoolSuffix)
	if err := os.Rename(path, claim); err != nil {
		return "", err
	}
	// A swap before rename moves the replacement instead. Leave it queued.
	moved, err := os.Lstat(claim)
	if err != nil {
		return "", err
	}
	if !moved.Mode().IsRegular() || !os.SameFile(opened, moved) {
		return "", fmt.Errorf("waiting call %s changed while claiming", path)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", err
	}
	drop := func(source, reason string, why error) (string, error) {
		countHookMiss(stderr, source, reason)
		fmt.Fprintf(stderr, "dp: waiting call not recorded: %v\n", why)
		return "", retireClaim(claim, opened)
	}
	var call spooledCall
	if err := json.Unmarshal(data, &call); err != nil {
		return drop("unknown", missPayloadInvalid, errors.New("its file cannot be read"))
	}
	defer func() {
		if r := recover(); r != nil {
			sourceName, err = drop(call.Source, missPanic, fmt.Errorf("panic: %v", r))
		}
	}()
	recorded, err := storeCall(s, call)
	if err != nil {
		if errors.Is(err, errNotStorable) {
			return drop(call.Source, missPayloadInvalid, err)
		}
		if time.Since(call.At) > spoolMaxAge {
			return drop(call.Source, classifyHookErr(err), err)
		}
		return "", err
	}
	if !recorded {
		return "", retireClaim(claim, opened)
	}
	return call.Source, retireClaim(claim, opened)
}

// removeCutOff removes the files of hooks that ended while they wrote them.
// Such a hook counted its own miss if its time limit ended it.
func removeCutOff(stderr io.Writer) {
	dir := spoolPath()
	entries, err := os.ReadDir(dir)
	if err != nil {
		fmt.Fprintf(stderr, "dp: checking partial calls: %v\n", err)
		return
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), spoolNew) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) { // a hook may have finished
				fmt.Fprintf(stderr, "dp: checking partial call: %v\n", err)
			}
			continue
		}
		if !info.Mode().IsRegular() || time.Since(info.ModTime()) <= time.Hour {
			continue
		}
		if err := os.Remove(filepath.Join(dir, e.Name())); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				fmt.Fprintf(stderr, "dp: removing partial call: %v\n", err)
			}
			continue
		}
		fmt.Fprintln(stderr, "dp: removed a waiting call that was only half written")
	}
}

// giveUpOld removes calls that have waited too long for a store that cannot be
// opened. The time is in the name of the file.
func giveUpOld(stderr io.Writer, names []string) {
	limit := fmt.Sprintf("%020d", time.Now().Add(-spoolMaxAge).UnixNano())
	for _, name := range names {
		if name >= limit {
			return
		}
		countHookMiss(stderr, "unknown", missStoreUnavailable)
		_ = os.Remove(filepath.Join(spoolPath(), name))
	}
}

// errNotStorable marks a call that no later try can store.
var errNotStorable = errors.New("the call cannot be stored")

// storeCall records one waiting call as its own hook would have: with the time,
// the ID and the environment of that hook. A call that was already stored, by
// a drain that ended before it removed the file, is not stored twice.
func storeCall(s store.Store, call spooledCall) (recorded bool, err error) {
	cfg, _ := config.LoadFrom(configPath)
	for _, name := range spoolEnvNames(cfg) {
		if v, ok := call.Env[name]; ok {
			os.Setenv(name, v)
		} else {
			os.Unsetenv(name)
		}
	}
	// The harness writes the outcome of a Codex call within a second of the
	// call, not of the drain.
	source.CodexRolloutWait = max(0, time.Second-time.Since(call.At))
	fields, err := extractCall(call.Raw, call.Source)
	if err != nil {
		return false, fmt.Errorf("%w: %w", errNotStorable, err)
	}
	if fields == nil {
		return false, nil // filtered by allowlist
	}
	_, err = ingest.IngestFields(ingest.WithCall(context.Background(), call.ID, call.At), s, fields, call.Source)
	if errors.Is(err, ingest.ErrInvalidCall) {
		err = fmt.Errorf("%w: %w", errNotStorable, err)
	}
	return err == nil, err
}

var drainLingers bool

var drainCmd = &cobra.Command{
	Use:   "drain",
	Short: "Store the tool calls that hooks have put down",
	Long: `Drain stores the calls that wait in the hook-spool folder next to the local
store, oldest first, and ends when none is left. With hook_spool on, the hooks
start it themselves; run it by hand after turning hook_spool off, or to see why
calls wait. Only one drain runs at a time.`,
	Example: `  dp drain`,
	Args:    cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		var linger time.Duration
		if drainLingers {
			linger = drainLinger
		}
		n, err := drainSpool(cmd.ErrOrStderr(), linger)
		if err != nil {
			return err
		}
		if jsonOutput {
			return json.NewEncoder(os.Stdout).Encode(map[string]int{"stored": n})
		}
		fmt.Printf("%d calls stored.\n", n)
		return nil
	},
}

func init() {
	drainCmd.Flags().BoolVar(&drainLingers, "linger", false, "wait a few seconds for more calls before ending")
	rootCmd.AddCommand(drainCmd)
}

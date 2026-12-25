package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/scbrown/desire-path/internal/config"
)

// defaultHookTimeLimit is the one total time a tool-call hook may take, from
// the start of the dp process to its exit: reading stdin, extracting fields,
// opening the store, writing the record and any network round trip together.
// When it runs out the tool call goes on and the miss is counted. A missed
// record is better than a waiting agent.
const defaultHookTimeLimit = time.Second

// hookMissCountTimeLimit bounds the write of one miss line. Counting a miss
// must never be what holds the call, so a counter that cannot be written in
// this time is dropped and only reported on stderr.
const hookMissCountTimeLimit = 50 * time.Millisecond

// hookMissFile is the cheap local counter: one appended line per miss, next
// to the local database. It is written without the store, so a miss is
// counted even when the store is busy, unavailable or remote.
const hookMissFile = "hook-misses.log"

// processStarted is when this dp process began. The time limit is measured
// from here, so the time spent before a command runs counts too.
var processStarted = time.Now()

// hookClockStart is where a hook's time limit starts counting. Tests that run
// many hooks inside one long-lived process start it at each hook instead.
var hookClockStart = func() time.Time { return processStarted }

// Miss reasons. The set is closed: every miss is counted under one of these.
const (
	missTimeout          = "timeout"
	missStoreBusy        = "store_busy"
	missStoreUnavailable = "store_unavailable"
	// missStoreMigrating: the local store does not exist yet or has an older
	// schema. A hook never creates or migrates it, because its time limit
	// could stop that work on every call; any ordinary dp command does it.
	missStoreMigrating    = "store_migrating"
	missRemoteUnreachable = "remote_unreachable"
	missInputUnreadable   = "input_unreadable"
	missPayloadInvalid    = "payload_invalid"
	missPanic             = "panic"
	// With hook_spool on: the folder for waiting calls is full, or the call
	// could not be written there.
	missSpoolFull        = "spool_full"
	missSpoolUnavailable = "spool_unavailable"
	missOther            = "other"
	// missPartial: the invocation row was written, but the limit ran out
	// before the rest of the record (a failed call's desire) was.
	missPartial = "partial"
	// missAdoptionAbandoned: the call was recorded, but the limit ran out
	// while the adoption collector was still observing it, so that
	// observation is lost.
	missAdoptionAbandoned = "adoption_abandoned"
)

// hookMissReasons lists the reasons in the order dp stats prints them.
var hookMissReasons = []string{
	missTimeout, missStoreBusy, missStoreUnavailable, missStoreMigrating, missRemoteUnreachable,
	missInputUnreadable, missPayloadInvalid, missPanic, missPartial,
	missAdoptionAbandoned, missSpoolFull, missSpoolUnavailable, missOther,
}

// hookTimeLimit is DP_HOOK_TIME_LIMIT, else the hook_time_limit config key,
// else one second. Both take a Go duration such as 1s or 750ms. The older
// DP_CODEX_HOOK_BUDGET is still read, but it can only lower the limit, never
// raise it past the total.
func hookTimeLimit() time.Duration {
	limit := defaultHookTimeLimit
	if d, ok := parseHookDuration(os.Getenv("DP_HOOK_TIME_LIMIT")); ok {
		limit = d
	} else if cfg, err := config.LoadFrom(configPath); err == nil {
		if d, ok := parseHookDuration(cfg.HookTimeLimit); ok {
			limit = d
		}
	}
	if d, ok := parseHookDuration(os.Getenv("DP_CODEX_HOOK_BUDGET")); ok && d < limit {
		limit = d
	}
	return limit
}

func parseHookDuration(v string) (time.Duration, bool) {
	if v == "" {
		return 0, false
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, false
	}
	return d, true
}

// hookErr tags an error with the miss reason it is counted under.
type hookErr struct {
	reason string
	err    error
}

func (e *hookErr) Error() string { return e.err.Error() }
func (e *hookErr) Unwrap() error { return e.err }

// missed wraps err so it is counted under reason; nil stays nil.
func missed(reason string, err error) error {
	if err == nil {
		return nil
	}
	return &hookErr{reason: reason, err: err}
}

// hookRun is the state one hook invocation shares with its time limit.
type hookRun struct {
	arm              chan time.Time
	armedAt          atomic.Pointer[time.Time]
	passThrough      atomic.Bool
	recorded         atomic.Bool
	invocationStored atomic.Bool
	adopting         atomic.Bool
	// otherHarness says the input read so far is another harness's payload,
	// not a Codex call: a limit that runs out then ends the run uncounted.
	otherHarness atomic.Bool
}

// notAHook marks this run as an ordinary command, not a harness hook (for
// example a payload piped into dp ingest by hand). Its result is then
// returned as it is, with no time limit and no miss count.
func (h *hookRun) notAHook() { h.passThrough.Store(true) }

// armNow starts the time limit from now. A run whose hook signal was absent
// calls it once its input turns out to be a hook payload, so the time spent
// reading that input never counts against it.
func (h *hookRun) armNow() { h.armAt(time.Now()) }

// armAt starts the time limit from start, once; a later call does nothing.
func (h *hookRun) armAt(start time.Time) {
	if !h.armedAt.CompareAndSwap(nil, &start) {
		return
	}
	h.arm <- start
}

// limitStart is where this run's time limit counts from: when it was armed,
// or now for a run not armed yet.
func (h *hookRun) limitStart() time.Time {
	if h != nil {
		if at := h.armedAt.Load(); at != nil {
			return *at
		}
	}
	return time.Now()
}

// hookSignalEnv names environment variables a harness sets for the hook
// commands it runs, and not for an ordinary shell: Claude Code and Cursor
// both set their project directory for a hook.
var hookSignalEnv = []string{"CLAUDE_PROJECT_DIR", "CURSOR_PROJECT_DIR"}

// hookSignalled reports whether this run is a harness hook by the hook's own
// signal, before any input is read. Every Codex line dp installs is a hook,
// so --source codex is always one. Without a signal a run is a hook only
// once its payload names a hook event; a payload fed by hand from a slow
// producer is therefore never cut by the limit while it is still arriving.
func hookSignalled(sourceName string) bool {
	if sourceName == "codex" {
		return true
	}
	for _, k := range hookSignalEnv {
		if os.Getenv(k) != "" {
			return true
		}
	}
	return false
}

// markRecorded says the record is written. A time limit that runs out after
// this point (for example on a metrics push) is not a missed record.
func (h *hookRun) markRecorded() { h.recorded.Store(true) }

// markInvocationStored says the invocation row is written, though the rest of
// the record may not be yet. A time limit that runs out between the two is
// counted as partial, not as a timeout.
func (h *hookRun) markInvocationStored() {
	if h != nil {
		h.invocationStored.Store(true)
	}
}

// markAdopting says the adoption collector has started observing a recorded
// call. A time limit that runs out from here on abandons that observation,
// and the loss is counted.
func (h *hookRun) markAdopting() { h.adopting.Store(true) }

// runHook runs one tool-call hook under the total time limit. The call always
// passes: an error, a panic or the time limit is reported on stderr, counted
// as a missed record, and the hook exits 0. Nothing is written to stdout,
// which a harness may read as a hook decision. When the limit runs out fn is
// abandoned; the process exits soon after, and SQLite rolls back any write
// it left open.
//
// signalled says the run is known to be a hook before it starts (see
// hookSignalled): the limit then counts from the start of the process. An
// unsignalled run has no limit until fn calls armNow.
func runHook(stderr io.Writer, sourceName string, limit time.Duration, signalled bool, fn func(*hookRun) error) error {
	h := &hookRun{arm: make(chan time.Time, 1)}
	if signalled {
		h.armAt(hookClockStart())
	}
	done := make(chan error, 1)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- missed(missPanic, fmt.Errorf("panic: %v", r))
			}
		}()
		done <- fn(h)
	}()

	var timerC <-chan time.Time
	var err error
wait:
	for {
		select {
		case start := <-h.arm:
			timer := time.NewTimer(time.Until(start.Add(limit)))
			defer timer.Stop()
			timerC = timer.C
			continue
		case err = <-done:
			break wait
		case <-timerC:
		}
		if h.passThrough.Load() {
			return <-done
		}
		if h.recorded.Load() {
			if h.adopting.Load() {
				countHookMiss(stderr, sourceName, missAdoptionAbandoned)
				fmt.Fprintf(stderr, "dp: adoption observation abandoned (the call is recorded): time limit of %v reached\n", limit)
				return nil
			}
			fmt.Fprintf(stderr, "dp: hook time limit (%v) reached after the call was recorded\n", limit)
			return nil
		}
		if h.invocationStored.Load() {
			countHookMiss(stderr, sourceName, missPartial)
			fmt.Fprintf(stderr, "dp: call only partly recorded (the call goes on): time limit of %v reached\n", limit)
			return nil
		}
		if h.otherHarness.Load() {
			fmt.Fprintf(stderr, "dp: hook time limit (%v) reached on another harness's payload\n", limit)
			return nil
		}
		countHookMiss(stderr, sourceName, missTimeout)
		fmt.Fprintf(stderr, "dp: call not recorded (the call goes on): time limit of %v reached\n", limit)
		return nil
	}
	if h.passThrough.Load() || err == nil {
		return err
	}
	// An error after the invocation row was written (a failed call's desire
	// that could not be stored) leaves the call partly recorded, whatever
	// caused it.
	if h.invocationStored.Load() && !h.recorded.Load() {
		countHookMiss(stderr, sourceName, missPartial)
		fmt.Fprintf(stderr, "dp: call only partly recorded (the call goes on): %v\n", err)
		return nil
	}
	countHookMiss(stderr, sourceName, classifyHookErr(err))
	fmt.Fprintf(stderr, "dp: call not recorded (the call goes on): %v\n", err)
	return nil
}

// classifyHookErr maps an error to one of the closed set of miss reasons.
func classifyHookErr(err error) string {
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "database is locked") || strings.Contains(msg, "sqlite_busy") ||
		strings.Contains(msg, "database table is locked") {
		return missStoreBusy
	}
	// A store that could not be opened is first checked for a network cause:
	// a remote store that cannot be reached is remote_unreachable, not
	// store_unavailable.
	var he *hookErr
	tagged := errors.As(err, &he)
	if tagged && he.reason != missStoreUnavailable {
		return he.reason
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return missTimeout
	}
	if networkCause(err) {
		return missRemoteUnreachable
	}
	if tagged {
		return he.reason
	}
	return missOther
}

// networkCause reports whether err comes from the network itself: a dial,
// DNS, timeout or connection error. An answer from the remote store, such as
// a 5xx status, is not one: the store was reached.
func networkCause(err error) bool {
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	for _, errno := range []error{
		syscall.ECONNREFUSED, syscall.ECONNRESET, syscall.ECONNABORTED,
		syscall.EHOSTUNREACH, syscall.ENETUNREACH, syscall.ETIMEDOUT,
	} {
		if errors.Is(err, errno) {
			return true
		}
	}
	return false
}

// hookMissPath is the counter file next to the local database.
func hookMissPath() string {
	return filepath.Join(filepath.Dir(dbPath), hookMissFile)
}

// countHookMiss appends one line to the counter file, within its own small
// time limit. A counter that cannot be written is reported, never waited on.
func countHookMiss(stderr io.Writer, sourceName, reason string) {
	line := fmt.Sprintf("%s %s %s\n", time.Now().UTC().Format(time.RFC3339), reason, sanitizeMissSource(sourceName))
	path := hookMissPath()
	done := make(chan error, 1)
	go func() {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
		if err != nil {
			done <- err
			return
		}
		// One short write with O_APPEND: concurrent hooks do not interleave.
		_, err = f.WriteString(line)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			fmt.Fprintf(stderr, "dp: missed record not counted: %v\n", err)
		}
	case <-time.After(hookMissCountTimeLimit):
		fmt.Fprintln(stderr, "dp: missed record not counted: counter file too slow")
	}
}

// sanitizeMissSource keeps a source label to a short, space-free token.
func sanitizeMissSource(s string) string {
	var b strings.Builder
	for _, r := range s {
		if b.Len() >= 32 {
			break
		}
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}

// HookMissStats is what dp stats reports about records hooks did not write.
type HookMissStats struct {
	Total    int            `json:"total"`
	Last24h  int            `json:"last_24h"`
	ByReason map[string]int `json:"by_reason"`
	BySource map[string]int `json:"by_source"`
}

// readHookMisses totals the counter file. A missing file is zero misses.
func readHookMisses(path string, now time.Time) (HookMissStats, error) {
	st := HookMissStats{ByReason: map[string]int{}, BySource: map[string]int{}}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	defer f.Close()
	known := map[string]bool{}
	for _, r := range hookMissReasons {
		known[r] = true
	}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) != 3 {
			continue
		}
		at, err := time.Parse(time.RFC3339, parts[0])
		if err != nil {
			continue
		}
		reason := parts[1]
		if !known[reason] {
			reason = missOther
		}
		st.Total++
		st.ByReason[reason]++
		st.BySource[parts[2]]++
		if now.Sub(at) <= 24*time.Hour {
			st.Last24h++
		}
	}
	return st, sc.Err()
}

// printHookMissesText prints the missed-records section of dp stats.
func printHookMissesText(w io.Writer, st HookMissStats) {
	fmt.Fprintln(w)
	fmt.Fprintf(w, "Missed records:     %d (last 24h: %d)\n", st.Total, st.Last24h)
	for _, r := range hookMissReasons {
		if n := st.ByReason[r]; n > 0 {
			fmt.Fprintf(w, "  %-20s %d\n", r, n)
		}
	}
	if len(st.BySource) > 1 {
		var names []string
		for k := range st.BySource {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			fmt.Fprintf(w, "  source %-13s %d\n", k, st.BySource[k])
		}
	}
}

// countMigratingMisses counts the store_migrating misses at or after since
// (every one when since is zero). A missing counter file is zero misses.
func countMigratingMisses(path string, since time.Time) (int, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	defer f.Close()
	since = since.Truncate(time.Second)
	n := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Fields(sc.Text())
		if len(parts) != 3 || parts[1] != missStoreMigrating {
			continue
		}
		at, err := time.Parse(time.RFC3339, parts[0])
		if err != nil || at.Before(since) {
			continue
		}
		n++
	}
	return n, sc.Err()
}

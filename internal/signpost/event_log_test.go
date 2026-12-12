package signpost

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func readEventFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		t.Fatalf("incomplete record in %s", path)
	}
	for _, line := range bytes.Split(bytes.TrimSuffix(b, []byte{'\n'}), []byte{'\n'}) {
		if len(line) > 0 && !json.Valid(line) {
			t.Fatalf("invalid JSON in %s", path)
		}
	}
	return b
}

func TestEventLogThresholdAndRetention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private", "events.jsonl")
	record := []byte("{\"n\":1}\n")
	limit := int64(2 * len(record))
	for i := 0; i < 2; i++ {
		if err := appendEventRecord(path, record, limit); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(path + ".1"); !os.IsNotExist(err) {
		t.Fatalf("rotated at equality: %v", err)
	}
	first := readEventFile(t, path)
	for i := 0; i < 5; i++ {
		if err := appendEventRecord(path, []byte(fmt.Sprintf("{\"n\":%d}\n", i+2)), limit); err != nil {
			t.Fatal(err)
		}
	}
	active := readEventFile(t, path)
	archive := readEventFile(t, path+".1")
	if len(active) > int(limit) || len(archive) > int(limit) || bytes.Equal(archive, first) {
		t.Fatalf("retention active=%q archive=%q", active, archive)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("want active, archive, persistent lock; got %v", files)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{path, path + ".1", path + ".lock"} {
			info, err := os.Stat(p)
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("private mode %s: %v %v", p, info, err)
			}
		}
		info, err := os.Stat(filepath.Dir(path))
		if err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("directory mode: %v %v", info, err)
		}
	}
}

func TestEventLogLegacyTail(t *testing.T) {
	for _, tc := range []struct{ name, raw, want string }{
		{"oversized", strings.Repeat("x", 100) + "\n{\"n\":1}\n{\"n\":2}\n", "{\"n\":1}\n{\"n\":2}\n"},
		{"clipped", "{\"long\":\"" + strings.Repeat("x", 40) + "\"}\n{\"n\":2}\n", "{\"n\":2}\n"},
		{"one byte over", strings.Repeat("{}\n", 7), strings.Repeat("{}\n", 6)},
		{"boundary", "{}\n{\"n\":1}\n{\"n\":2}\n{}\n", "{\"n\":1}\n{\"n\":2}\n{}\n"},
		{"incomplete", "{\"n\":1}\n{\"n\":2}\npartial", "{\"n\":2}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "events.jsonl")
			if err := os.WriteFile(path, []byte(tc.raw), 0644); err != nil {
				t.Fatal(err)
			}
			if err := appendEventRecord(path, []byte("{\"n\":3}\n"), 20); err != nil {
				t.Fatal(err)
			}
			if got := string(readEventFile(t, path+".1")); got != tc.want {
				t.Fatalf("archive=%q want=%q", got, tc.want)
			}
			if got := string(readEventFile(t, path)); got != "{\"n\":3}\n" {
				t.Fatal(got)
			}
		})
	}
}

func TestEventLogFailures(t *testing.T) {
	t.Run("oversized record", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "events.jsonl")
		if err := AppendEvent(path, Event{EventID: strings.Repeat("x", EventLogMaxRecordBytes)}); err == nil {
			t.Fatal("oversized record accepted")
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("created log: %v", err)
		}
	})
	t.Run("disabled", func(t *testing.T) {
		if err := AppendEvent("", Event{}); err != nil {
			t.Fatal(err)
		}
	})
	for _, suffix := range []string{"", ".1", ".lock"} {
		t.Run("directory"+suffix, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "events.jsonl")
			if suffix != "" {
				if err := os.WriteFile(path, []byte("{\"n\":1}\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(path+suffix, 0700); err != nil {
				t.Fatal(err)
			}
			if err := appendEventRecord(path, []byte("{\"n\":2}\n"), 8); err == nil {
				t.Fatal("nonregular path accepted")
			}
			if suffix != "" && string(readEventFile(t, path)) != "{\"n\":1}\n" {
				t.Fatal("active changed on failure")
			}
			temps, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".dp-events-*"))
			if len(temps) != 0 {
				t.Fatalf("temporary files: %v", temps)
			}
		})
	}
	t.Run("symlink", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "events.jsonl")
		target := path + "-target"
		if err := os.WriteFile(target, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Skip(err)
		}
		if err := AppendEvent(path, Event{}); err == nil {
			t.Fatal("symlink accepted")
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != "preserve" {
			t.Fatal("target changed")
		}
	})
}

func TestEventLogProcess(t *testing.T) {
	path := os.Getenv("DP_TEST_EVENT_LOG")
	if path == "" {
		return
	}
	for i := 0; i < 20; i++ {
		event := Event{EventID: fmt.Sprintf("%s-%d", os.Getenv("DP_TEST_EVENT_WRITER"), i), Timestamp: time.Unix(int64(i+1), 0).UTC()}
		deadline := time.Now().Add(5 * time.Second)
		for {
			err := AppendEvent(path, event)
			if err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond)
		}
	}
}

func TestEventLogConcurrentProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	// Start near the production threshold so concurrent writers also rotate.
	seed := bytes.Repeat([]byte("{}\n"), EventLogMaxBytes/3)
	if err := os.WriteFile(path, seed, 0644); err != nil {
		t.Fatal(err)
	}
	cmds := make([]*exec.Cmd, 6)
	for i := range cmds {
		cmd := exec.Command(os.Args[0], "-test.run=^TestEventLogProcess$")
		cmd.Env = append(os.Environ(), "DP_TEST_EVENT_LOG="+path, fmt.Sprintf("DP_TEST_EVENT_WRITER=%d", i))
		var output bytes.Buffer
		cmd.Stdout = &output
		cmd.Stderr = &output
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds[i] = cmd
	}
	for _, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("child: %v %s", err, cmd.Stdout)
		}
	}
	seen := map[string]bool{}
	for _, p := range []string{path + ".1", path} {
		b := readEventFile(t, p)
		if len(b) > EventLogMaxBytes {
			t.Fatal("generation over cap")
		}
		for _, line := range bytes.Split(b, []byte{'\n'}) {
			var event Event
			if len(line) == 0 {
				continue
			}
			if err := json.Unmarshal(line, &event); err != nil {
				t.Fatal(err)
			}
			if event.EventID != "" {
				if seen[event.EventID] {
					t.Fatalf("duplicate %s", event.EventID)
				}
				seen[event.EventID] = true
			}
		}
	}
	if len(seen) != 120 {
		t.Fatalf("retained %d of 120 events", len(seen))
	}
}

func TestEventLogLockContention(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	lock, err := privateEventFile(path+".lock", os.O_CREATE|os.O_RDWR)
	if err != nil {
		t.Fatal(err)
	}
	if err := lockEventFile(lock); err != nil {
		lock.Close()
		t.Fatal(err)
	}
	start := time.Now()
	if err := AppendEvent(path, Event{}); err == nil {
		t.Fatal("contended lock accepted")
	}
	if time.Since(start) > time.Second {
		t.Fatal("waited on lock")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := AppendEvent(path, Event{}); err != nil {
		t.Fatalf("lock not released: %v", err)
	}
}

func TestEventLogIncompleteTail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte("{\"n\":1}\n{\"partial\":"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := appendEventRecord(path, []byte("{\"n\":2}\n"), EventLogMaxBytes); err != nil {
		t.Fatal(err)
	}
	if got := string(readEventFile(t, path+".1")); got != "{\"n\":1}\n" {
		t.Fatalf("archive %q", got)
	}
	if got := string(readEventFile(t, path)); got != "{\"n\":2}\n" {
		t.Fatalf("active %q", got)
	}
}

func TestEventLogRepairsPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permissions")
	}
	path := filepath.Join(t.TempDir(), "events.jsonl")
	for _, p := range []string{path, path + ".lock"} {
		if err := os.WriteFile(p, nil, 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := AppendEvent(path, Event{}); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, path + ".lock"} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatalf("mode %s: %v %v", p, info, err)
		}
	}
}

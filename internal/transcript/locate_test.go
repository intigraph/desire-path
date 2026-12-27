package transcript

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

func line(kind, id string, at int) string {
	head := fmt.Sprintf(`"uuid":"u%s%d","sessionId":"sess","timestamp":%q`, id, at, t0.Add(time.Duration(at)*time.Second).Format(time.RFC3339Nano))
	switch kind {
	case markHuman:
		return `{"type":"user",` + head + `,"message":{"role":"user","content":"go"}}` + "\n"
	case markTool:
		return `{"type":"assistant",` + head + `,"message":{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"Read","input":{}}]}}` + "\n"
	case markEnd:
		return `{"type":"system","subtype":"turn_duration",` + head + `}` + "\n"
	}
	return `{"type":"summary","summary":"no time or session"}` + "\n"
}

// reference answers from a full Parse, which Locate must equal.
func reference(t *testing.T, path, id string) (Position, bool) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	turns, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		for _, step := range turn.Steps {
			if step.ToolUseID == id {
				return Position{turn.SessionID, turn.Index, step.Sequence, len(turn.Steps)}, true
			}
		}
	}
	return Position{}, false
}

func agree(t *testing.T, path, id, dir string) Position {
	t.Helper()
	want, wantOK := reference(t, path, id)
	got, ok, err := Locate(path, id, dir)
	if err != nil || got != want || ok != wantOK {
		t.Fatalf("Locate(%s) = %+v %v %v, full parse says %+v %v", id, got, ok, err, want, wantOK)
	}
	return got
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func appendTo(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func saved(t *testing.T, path, dir string) cursor {
	t.Helper()
	raw, err := os.ReadFile(cursorPath(path, dir))
	if err != nil {
		t.Fatal(err)
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

// Random sessions, grown a few lines at a time, with late and equal timestamps,
// unclosed turns, tools outside a turn and events with no time.
func TestLocateEqualsFullParseWhileATranscriptGrows(t *testing.T) {
	for seed := range int64(40) {
		r := rand.New(rand.NewSource(seed))
		path, dir := filepath.Join(t.TempDir(), "s.jsonl"), t.TempDir()
		write(t, path, "")
		var ids []string
		for step := range 60 {
			for range 1 + r.Intn(3) {
				at := step*2 - r.Intn(12)*r.Intn(2)
				kind := []string{markTool, markTool, markTool, markHuman, markEnd, "other"}[r.Intn(6)]
				id := fmt.Sprintf("toolu_%d", len(ids))
				if kind == markTool {
					ids = append(ids, id)
				}
				appendTo(t, path, line(kind, id, at))
			}
			agree(t, path, "missing", dir)
			if len(ids) > 0 {
				agree(t, path, ids[len(ids)-1], dir)
				agree(t, path, ids[r.Intn(len(ids))], dir)
			}
		}
	}
}

func TestLocateReadsOnlyNewBytes(t *testing.T) {
	path, dir := filepath.Join(t.TempDir(), "s.jsonl"), t.TempDir()
	first := line(markHuman, "", 0) + line(markTool, "a", 1)
	write(t, path, first)
	agree(t, path, "a", dir)
	if got := saved(t, path, dir).Offset; got != int64(len(first)) {
		t.Fatalf("saved offset %d, want %d", got, len(first))
	}
	// Damage a consumed line outside the checked tail: a second read of it would fail.
	pad := strings.Repeat(line("other", "", 0), 40)
	write(t, path, first+pad+line(markTool, "b", 2))
	os.RemoveAll(dir)
	agree(t, path, "b", dir)
	raw, _ := os.ReadFile(path)
	raw[0] = '!'
	write(t, path, string(raw))
	appendTo(t, path, line(markTool, "c", 3))
	got, ok, err := Locate(path, "c", dir)
	if want := (Position{"sess", 0, 2, 3}); err != nil || !ok || got != want {
		t.Fatalf("got %+v %v %v, want %+v", got, ok, err, want)
	}
}

func TestLocateStartsOverWhenTheTranscriptChanged(t *testing.T) {
	path, dir := filepath.Join(t.TempDir(), "s.jsonl"), t.TempDir()
	long := line(markHuman, "", 0) + line(markEnd, "", 1) + line(markHuman, "", 2) + line(markTool, "a", 3)
	write(t, path, long)
	if got := agree(t, path, "a", dir); got.Turn != 1 {
		t.Fatalf("turn %d, want 1", got.Turn)
	}
	short := line(markHuman, "", 0) + line(markTool, "a", 1)
	for name, content := range map[string]string{"cut": short, "replaced": short + strings.Repeat(line("other", "", 0), 20)} {
		write(t, path, content)
		if got := agree(t, path, "a", dir); got.Turn != 0 {
			t.Fatalf("%s: turn %d, want 0", name, got.Turn)
		}
	}
	for name, content := range map[string]string{"corrupt": "{", "other version": `{"version":99,"offset":5}`} {
		write(t, cursorPath(path, dir), content)
		if got := agree(t, path, "a", dir); got.Turn != 0 {
			t.Fatalf("%s cursor: turn %d, want 0", name, got.Turn)
		}
	}
}

func TestLocateLastLineWithoutNewline(t *testing.T) {
	path, dir := filepath.Join(t.TempDir(), "s.jsonl"), t.TempDir()
	tool := strings.TrimSuffix(line(markTool, "a", 1), "\n")
	write(t, path, line(markHuman, "", 0)+tool)
	agree(t, path, "a", dir)
	agree(t, path, "a", dir) // not counted twice
	appendTo(t, path, "\n"+line(markTool, "b", 2))
	if got := agree(t, path, "b", dir); got.Length != 2 {
		t.Fatalf("length %d, want 2", got.Length)
	}
	// Half a line is not an answer, as with a full parse, and is read again later.
	next := line(markTool, "c", 3)
	appendTo(t, path, next[:20])
	if _, _, err := Locate(path, "b", dir); err == nil {
		t.Fatal("half a line was accepted")
	}
	appendTo(t, path, next[20:])
	agree(t, path, "c", dir)
}

func TestLocateWithoutAUsableCursorDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.jsonl")
	write(t, path, line(markHuman, "", 0)+line(markTool, "a", 1))
	agree(t, path, "a", "")
	blocked := filepath.Join(t.TempDir(), "file")
	write(t, blocked, "")
	agree(t, path, "a", filepath.Join(blocked, "sub"))
	if _, _, err := Locate(filepath.Join(t.TempDir(), "none"), "a", ""); err == nil {
		t.Fatal("a missing transcript was accepted")
	}
}

func TestCursorIsPrivateSmallAndExpires(t *testing.T) {
	path, dir := filepath.Join(t.TempDir(), "s.jsonl"), filepath.Join(t.TempDir(), "cursors")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old, recent := filepath.Join(dir, "old.json"), filepath.Join(dir, "recent.json")
	write(t, old, "{}")
	write(t, recent, "{}")
	past := time.Now().Add(-cursorMaxAge - time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	write(t, path, strings.Replace(line(markHuman, "", 0), `"go"`, `"SECRET words"`, 1)+line(markTool, "a", 1))
	agree(t, path, "a", dir)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Error("an expired cursor was kept")
	}
	if _, err := os.Stat(recent); err != nil {
		t.Error("a recent cursor was removed")
	}
	raw, err := os.ReadFile(cursorPath(path, dir))
	if err != nil || strings.Contains(string(raw), "SECRET") {
		t.Fatalf("cursor holds message content or is unreadable: %v", err)
	}
	if info, _ := os.Stat(cursorPath(path, dir)); info.Mode().Perm() != 0o600 {
		t.Errorf("cursor mode %v", info.Mode())
	}
}

func TestLocateAfterLargeRewrite(t *testing.T) {
	for _, size := range []int{1024, 11 << 20} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			path, dir := filepath.Join(t.TempDir(), "s.jsonl"), t.TempDir()
			write(t, path, line(markHuman, "", 0)+line(markTool, "before", 1))
			agree(t, path, "before", dir)

			// Replace the transcript with out-of-order prompts and a tool result.
			result := `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"` + strings.Repeat("x", size) + `"}]}}` + "\n"
			write(t, path, line(markHuman, "", 3)+line(markHuman, "", 2)+result)
			for i, id := range []string{"after", "later"} {
				appendTo(t, path, line(markTool, id, 4+i))
				got, ok, err := Locate(path, id, dir)
				want := Position{"sess", 1, i, i + 1}
				if err != nil || !ok || got != want {
					t.Errorf("Locate(%s) = %+v %v %v, want %+v", id, got, ok, err, want)
				}
			}
			if pos, ok := reference(t, path, "later"); !ok || pos != (Position{"sess", 1, 1, 2}) {
				t.Fatalf("full parse disagrees: %+v, found %v", pos, ok)
			}
		})
	}
}

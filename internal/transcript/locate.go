package transcript

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Position is where one tool call sits in its session.
type Position struct {
	SessionID string
	Turn      int // 0-based turn number in session
	Sequence  int // 0-based position in turn
	Length    int // tool calls in the turn so far
}

const (
	cursorVersion = 1
	tailBytes     = 1024
	cursorMaxAge  = 30 * 24 * time.Hour
	// Both readers must fit large tool results. A scanner error leaves
	// the cursor before that record on every subsequent lookup.
	maxLine = 32 << 20
)

const (
	markHuman = "h" // a human message opens a turn
	markTool  = "t" // one tool call
	markEnd   = "e" // turn_duration closes the turn
)

// mark is one event that decides where turns begin, end and what they hold.
type mark struct {
	Kind string    `json:"k"`
	At   time.Time `json:"a"`
	ID   string    `json:"i,omitempty"`
}

// cursor remembers what was read, so the next call reads only new lines. A turn
// number counts from the start of the session and lines can be out of time order,
// so it keeps every mark: a few bytes per tool call, never message content.
type cursor struct {
	Version   int       `json:"version"`
	Offset    int64     `json:"offset"`
	Tail      []byte    `json:"tail"` // hash of the bytes just before Offset
	SessionID string    `json:"session_id"`
	SessionAt time.Time `json:"session_at"`
	Marks     []mark    `json:"marks"`
}

// Locate finds toolUseID in the transcript at path. The answer equals searching
// Parse's turns, but only bytes added since the last call are read. cursorDir holds
// one small file per transcript; losing it costs one full read. An empty cursorDir
// reads the whole transcript.
func Locate(path, toolUseID, cursorDir string) (Position, bool, error) {
	found, err := LocateAll(path, []string{toolUseID}, cursorDir)
	pos, ok := found[toolUseID]
	return pos, ok, err
}

// LocateAll is Locate for several tool calls in one read. Calls that are not in
// the transcript are left out of the result.
func LocateAll(path string, toolUseIDs []string, cursorDir string) (map[string]Position, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	name := cursorPath(path, cursorDir)
	c := loadCursor(name, f)
	start := c.Offset
	final, readErr := c.advance(f)
	if name != "" && c.Offset != start {
		// Best effort: an unsaved cursor only means more to read next time.
		_ = c.save(name, start == 0)
	}
	if readErr != nil {
		return nil, readErr
	}
	if final != nil {
		c.apply(final) // valid last line without its newline: used, not saved
	}
	return c.find(toolUseIDs), nil
}

func cursorPath(path, dir string) string {
	abs, err := filepath.Abs(path)
	if dir == "" || err != nil {
		return ""
	}
	return filepath.Join(dir, fmt.Sprintf("%x.json", sha256.Sum256([]byte(abs))))
}

// loadCursor returns the saved cursor, or an empty one when it is missing, from
// another version, or no longer matches a transcript that was replaced or cut.
func loadCursor(name string, f *os.File) *cursor {
	fresh := &cursor{Version: cursorVersion}
	if name == "" {
		return fresh
	}
	raw, err := os.ReadFile(name)
	if err != nil {
		return fresh
	}
	var c cursor
	if json.Unmarshal(raw, &c) != nil || c.Version != cursorVersion || c.Offset <= 0 {
		return fresh
	}
	tail, err := tailHash(f, c.Offset)
	if err != nil || !bytes.Equal(tail, c.Tail) {
		return fresh
	}
	return &c
}

func tailHash(f io.ReaderAt, offset int64) ([]byte, error) {
	buf := make([]byte, min(offset, tailBytes))
	if _, err := f.ReadAt(buf, offset-int64(len(buf))); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(buf)
	return sum[:], nil
}

// advance reads the complete lines after the cursor. A last line that has no
// newline yet is returned instead of consumed, so it is read again next time.
func (c *cursor) advance(f *os.File) (*event, error) {
	if _, err := f.Seek(c.Offset, io.SeekStart); err != nil {
		return nil, err
	}
	offset, complete := c.Offset, false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), maxLine)
	scanner.Split(func(data []byte, atEOF bool) (int, []byte, error) {
		n, line, err := bufio.ScanLines(data, atEOF)
		if n > 0 {
			offset += int64(n)
			complete = data[n-1] == '\n'
		}
		return n, line, err
	})
	var last *event
	var err error
	for scanner.Scan() {
		var e event
		if line := scanner.Bytes(); len(line) > 0 {
			if err = json.Unmarshal(line, &e); err != nil {
				err = fmt.Errorf("transcript line ending at byte %d: %w", offset, err)
				break
			}
		}
		if !complete {
			last = &e
			break
		}
		c.apply(&e)
		c.Offset = offset
	}
	err = errors.Join(err, scanner.Err())
	if c.Offset > 0 {
		tail, tailErr := tailHash(f, c.Offset)
		c.Tail, err = tail, errors.Join(err, tailErr)
	}
	return last, err
}

// apply records what the event says about turns. The rules are Parse's.
func (c *cursor) apply(e *event) {
	if e.SessionID != "" && (c.SessionID == "" || e.Timestamp.Before(c.SessionAt)) {
		c.SessionID, c.SessionAt = e.SessionID, e.Timestamp
	}
	switch {
	case isHumanText(e):
		c.Marks = append(c.Marks, mark{Kind: markHuman, At: e.Timestamp})
	case e.Type == "system" && e.Subtype == "turn_duration":
		c.Marks = append(c.Marks, mark{Kind: markEnd, At: e.Timestamp})
	case e.Type == "assistant":
		if block, err := extractToolUse(e); err == nil && block != nil {
			c.Marks = append(c.Marks, mark{Kind: markTool, At: e.Timestamp, ID: block.ID})
		}
	}
}

// find returns the position of each wanted tool call the marks contain.
func (c *cursor) find(toolUseIDs []string) map[string]Position {
	wanted := make(map[string]bool, len(toolUseIDs))
	for _, id := range toolUseIDs {
		wanted[id] = true
	}
	marks := append([]mark(nil), c.Marks...)
	sort.SliceStable(marks, func(i, j int) bool { return marks[i].At.Before(marks[j].At) })
	found := make(map[string]Position)
	var inTurn []string // wanted calls in the open turn, which still need its length
	turn, length, open := 0, 0, false
	closeTurn := func() {
		for _, id := range inTurn {
			pos := found[id]
			pos.Length = length
			found[id] = pos
		}
		inTurn = nil
	}
	for _, m := range marks {
		if m.Kind == markTool {
			if open {
				if _, seen := found[m.ID]; wanted[m.ID] && !seen {
					found[m.ID] = Position{SessionID: c.SessionID, Turn: turn, Sequence: length}
					inTurn = append(inTurn, m.ID)
				}
				length++
			}
			continue
		}
		if open {
			closeTurn()
			turn++
		}
		open, length = m.Kind == markHuman, 0
	}
	closeTurn()
	return found
}

// save replaces the cursor file in one step, so parallel calls never see half of
// one. A new transcript also clears cursors nothing has used for a month.
func (c *cursor) save(name string, isNew bool) error {
	dir := filepath.Dir(name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if isNew {
		pruneCursors(dir, time.Now().Add(-cursorMaxAge))
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(raw)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

func pruneCursors(dir string, before time.Time) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.ModTime().Before(before) {
			continue
		}
		if info.Mode().IsRegular() {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		} else if info.IsDir() && strings.HasSuffix(entry.Name(), pendingSuffix) {
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}
}

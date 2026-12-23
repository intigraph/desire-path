package transcript

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Pending is a stored row whose tool call was not in the transcript yet.
type Pending struct {
	Row       string // ID of the stored row
	ToolUseID string
}

const (
	pendingSuffix = ".pending"
	// A call that stays missing this long is not coming, for example one that
	// belongs to another transcript.
	pendingMaxAge = time.Hour
	maxToolUseID  = 80
)

// Each pending row is one empty file named after the row and its tool call, so
// parallel calls in a session never overwrite each other's entries.
func pendingDir(path, cursorDir string) string {
	name := cursorPath(path, cursorDir)
	if name == "" {
		return ""
	}
	return strings.TrimSuffix(name, ".json") + pendingSuffix
}

func (p Pending) file() string {
	return p.Row + "." + hex.EncodeToString([]byte(p.ToolUseID))
}

// LoadPending lists the transcript's pending rows and drops the expired ones.
func LoadPending(path, cursorDir string) []Pending {
	dir := pendingDir(path, cursorDir)
	if dir == "" {
		return nil
	}
	entries, _ := os.ReadDir(dir)
	var out []Pending
	for _, entry := range entries {
		row, encoded, ok := strings.Cut(entry.Name(), ".")
		id, err := hex.DecodeString(encoded)
		info, infoErr := entry.Info()
		if !ok || err != nil || infoErr != nil {
			continue
		}
		if time.Since(info.ModTime()) > pendingMaxAge {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
			continue
		}
		out = append(out, Pending{Row: row, ToolUseID: string(id)})
	}
	return out
}

// SavePending remembers a stored row so a later call can fill in its turn.
func SavePending(path, cursorDir string, p Pending) error {
	dir := pendingDir(path, cursorDir)
	if dir == "" || p.Row == "" || strings.ContainsAny(p.Row, "./\\") || len(p.ToolUseID) > maxToolUseID {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, p.file()), nil, 0o600)
}

// DropPending forgets a row that has its turn.
func DropPending(path, cursorDir string, p Pending) {
	if dir := pendingDir(path, cursorDir); dir != "" {
		_ = os.Remove(filepath.Join(dir, p.file()))
	}
}

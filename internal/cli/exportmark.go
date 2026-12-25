package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// exportMark records how far dp entity-use has read the invocations of one
// database, so dp prune never drops response text the export has not seen.
// It lives in a file beside the database, not in a table: recording it needs
// no schema change.
type exportMark struct {
	// Until: every invocation recorded before it, up to MaxRowID, was read.
	Until time.Time `json:"until"`
	// MaxRowID is the largest invocation rowid when the export started; a
	// row written after it was not read, whatever its timestamp.
	MaxRowID int64 `json:"max_rowid"`
}

// exportMarkPath is the mark file of the database at db.
func exportMarkPath(db string) string { return db + ".entity-use.json" }

// readExportMark returns the mark of db, or ok false when none was written.
func readExportMark(db string) (exportMark, bool, error) {
	var m exportMark
	b, err := os.ReadFile(exportMarkPath(db))
	if errors.Is(err, os.ErrNotExist) {
		return m, false, nil
	}
	if err != nil {
		return m, false, fmt.Errorf("read export mark: %w", err)
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, false, fmt.Errorf("read export mark %s: %w", exportMarkPath(db), err)
	}
	return m, true, nil
}

// advanceExportMark writes m unless the existing mark already reaches
// further, so an export over an older window never moves the mark back.
func advanceExportMark(db string, m exportMark) error {
	old, ok, err := readExportMark(db)
	if err != nil {
		return err
	}
	if ok && !m.Until.After(old.Until) {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	path := exportMarkPath(db)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".entity-use-*.json")
	if err != nil {
		return fmt.Errorf("write export mark: %w", err)
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return fmt.Errorf("write export mark: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write export mark: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write export mark: %w", err)
	}
	return nil
}

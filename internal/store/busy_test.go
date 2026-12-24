package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/scbrown/desire-path/internal/model"
)

// Each hook is its own process with its own store. One that finds the database
// locked must wait and then keep its record.
func TestRecordWaitsForAnotherWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desires.db")
	holder, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	tx, err := holder.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("UPDATE schema_version SET version = version"); err != nil {
		t.Fatal(err)
	}

	const writers = 4
	done := make(chan error, writers)
	for i := range writers {
		go func() {
			s, err := New(path)
			if err == nil {
				defer s.Close()
				err = s.RecordInvocation(t.Context(), model.Invocation{
					ID: fmt.Sprint(i), Source: "test", ToolName: "Bash", Timestamp: time.Now()})
			}
			done <- err
		}()
	}
	select {
	case err := <-done:
		t.Errorf("a writer did not wait for the lock: %v", err)
		done <- err
	case <-time.After(300 * time.Millisecond):
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for range writers {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
	var rows int
	if err := holder.db.QueryRow("SELECT count(*) FROM invocations").Scan(&rows); err != nil || rows != writers {
		t.Errorf("stored %d of %d, %v", rows, writers, err)
	}
}

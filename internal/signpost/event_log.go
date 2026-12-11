package signpost

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// EventLogMaxBytes caps each managed event log generation.
const EventLogMaxBytes = 4 << 20

// EventLogMaxRecordBytes includes the newline and fits the bounded evidence tail.
const EventLogMaxRecordBytes = 64 << 10

// AppendEvent appends one complete evaluation record, retaining one generation
// at path+".1". Logging is best effort: lock contention returns immediately.
func AppendEvent(path string, event Event) error {
	if path == "" {
		return nil
	}
	b, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encoding signpost event: %w", err)
	}
	b = append(b, '\n')
	if len(b) > EventLogMaxRecordBytes {
		return errors.New("signpost event exceeds record limit")
	}
	return appendEventRecord(path, b, EventLogMaxBytes)
}

func appendEventRecord(path string, record []byte, limit int64) (err error) {
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	lock, err := privateEventFile(path+".lock", os.O_CREATE|os.O_RDWR)
	if err != nil {
		return err
	}
	// Closing releases the OS lock even when a process exits unexpectedly.
	defer func() { err = errors.Join(err, lock.Close()) }()
	if err = lockEventFile(lock); err != nil {
		return fmt.Errorf("locking signpost log: %w", err)
	}
	f, err := privateEventFile(path, os.O_CREATE|os.O_RDWR|os.O_APPEND)
	if err != nil {
		return err
	}
	defer func() {
		if f != nil {
			err = errors.Join(err, f.Close())
		}
	}()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	var last [1]byte
	if info.Size() > 0 {
		if _, err = f.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
	}
	if info.Size()+int64(len(record)) > limit || (info.Size() > 0 && last[0] != '\n') {
		// Read at most one generation plus a boundary byte for legacy logs.
		// Inspect the preceding byte to preserve a complete boundary record.
		start := max(int64(0), info.Size()-limit)
		tail, readErr := io.ReadAll(io.NewSectionReader(f, start, limit))
		if readErr != nil {
			return readErr
		}
		if start > 0 {
			var preceding [1]byte
			if _, err = f.ReadAt(preceding[:], start-1); err != nil {
				return err
			}
			if preceding[0] != '\n' {
				if i := bytes.IndexByte(tail, '\n'); i >= 0 {
					tail = tail[i+1:]
				} else {
					tail = nil
				}
			}
		}
		if i := bytes.LastIndexByte(tail, '\n'); i >= 0 {
			tail = tail[:i+1]
		} else {
			tail = nil
		}
		if err = replaceEventFile(path+".1", tail); err != nil {
			return fmt.Errorf("retaining signpost log: %w", err)
		}
		// Close our descriptor before replacement (required on Windows).
		closeErr := f.Close()
		f = nil
		if closeErr != nil {
			return closeErr
		}
		// Readers see either the old file or the new complete record, never a gap.
		return replaceEventFile(path, record)
	}
	n, writeErr := f.Write(record)
	if writeErr == nil && n != len(record) {
		writeErr = io.ErrShortWrite
	}
	if writeErr != nil {
		return errors.Join(writeErr, f.Truncate(info.Size()))
	}
	return nil
}

func checkEventFile(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("signpost log path is not a regular file")
	}
	return nil
}

func privateEventFile(path string, flags int) (*os.File, error) {
	if err := checkEventFile(path); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Chmod(0600); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func replaceEventFile(path string, data []byte) (err error) {
	if err = checkEventFile(path); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".dp-events-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() {
		// After rename the temporary pathname is intentionally absent.
		if removeErr := os.Remove(name); !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, removeErr)
		}
	}()
	n, writeErr := f.Write(data)
	if writeErr == nil && n != len(data) {
		writeErr = io.ErrShortWrite
	}
	if err = errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	return os.Rename(name, path)
}

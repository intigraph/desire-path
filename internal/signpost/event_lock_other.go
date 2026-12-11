//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !dragonfly && !windows

package signpost

import (
	"errors"
	"os"
)

func lockEventFile(f *os.File) error {
	return errors.New("signpost log locking unsupported on this platform")
}

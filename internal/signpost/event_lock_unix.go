//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package signpost

import (
	"os"
	"syscall"
)

func lockEventFile(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}

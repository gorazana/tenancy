//go:build !windows

package storage

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

const (
	lockShared    = syscall.LOCK_SH
	lockExclusive = syscall.LOCK_EX
	openNoFollow  = syscall.O_NOFOLLOW
)

// tryFlock takes a non-blocking flock; false means another holder conflicts.
func tryFlock(file *os.File, operation int) (bool, error) {
	err := syscall.Flock(int(file.Fd()), operation|syscall.LOCK_NB)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
		return false, nil
	}
	return false, fmt.Errorf("acquire tenant lock: %w", err)
}

func unlockFile(file *os.File) {
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}

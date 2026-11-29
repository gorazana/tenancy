//go:build windows

package storage

import (
	"errors"
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// Windows has no flock: LockFileEx on the whole file gives the same shared
// and exclusive, non-blocking semantics. Windows does not follow symlinks the
// way O_NOFOLLOW guards against on Unix, so no extra open flag is used.
const (
	lockShared    = 0
	lockExclusive = 1
	openNoFollow  = 0
)

// tryFlock takes a non-blocking file lock; false means another holder conflicts.
func tryFlock(file *os.File, operation int) (bool, error) {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if operation == lockExclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	var overlapped windows.Overlapped
	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &overlapped)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return false, nil
	}
	return false, fmt.Errorf("acquire tenant lock: %w", err)
}

func unlockFile(file *os.File) {
	var overlapped windows.Overlapped
	_ = windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlapped)
}

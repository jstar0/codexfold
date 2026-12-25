//go:build windows

package storage

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func tryLockLease(file *os.File) (bool, error) {
	return tryLock(file, windows.LOCKFILE_EXCLUSIVE_LOCK)
}

func tryShareLease(file *os.File) (bool, error) { return tryLock(file, 0) }

func tryLock(file *os.File, how uint32) (bool, error) {
	overlapped := new(windows.Overlapped)
	err := windows.LockFileEx(windows.Handle(file.Fd()), how|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, overlapped)
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return false, nil
	}
	return err == nil, err
}

// leaseBeingRemoved reports the short moment in which Windows neither opens nor
// creates a file, because its removal is not complete.
func leaseBeingRemoved(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

func unlockLease(file *os.File) error {
	return windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, new(windows.Overlapped))
}

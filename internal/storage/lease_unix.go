//go:build darwin || linux

package storage

import (
	"errors"
	"os"
	"syscall"
)

func tryLockLease(file *os.File) (bool, error) { return tryLock(file, syscall.LOCK_EX) }

func tryShareLease(file *os.File) (bool, error) { return tryLock(file, syscall.LOCK_SH) }

func tryLock(file *os.File, how int) (bool, error) {
	err := syscall.Flock(int(file.Fd()), how|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
		return false, nil
	}
	return err == nil, err
}

func leaseBeingRemoved(error) bool { return false }

func unlockLease(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}

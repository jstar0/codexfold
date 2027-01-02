package service

import (
	"errors"
	"fmt"
	"os"
)

// ErrNotTheService means that there was nothing to end.
var ErrNotTheService = errors.New("it was not ended, because it is not the service")

// EndHanging ends process pid if it still holds the lock at lockPath, and says why
// if it did not. A service that hangs cannot be asked to end. Ending it loses
// nothing, as in a crash.
func EndHanging(lockPath string, pid int) error {
	// The process is opened first. So even if it ends now and its number is given
	// to another one, this does not end that one.
	process, err := os.FindProcess(pid)
	if err != nil {
		return fmt.Errorf("process %d: %w: %w", pid, ErrNotTheService, err)
	}
	defer process.Release()
	lock, err := InspectProcessLock(lockPath)
	switch {
	case err != nil:
		return fmt.Errorf("process %d was not ended: %w", pid, err)
	case !lock.Held:
		return fmt.Errorf("process %d: %w any more", pid, ErrNotTheService)
	case lock.PID == 0:
		return fmt.Errorf("process %d was not ended: the lock does not say which process is the service", pid)
	case lock.PID != pid || pid == os.Getpid():
		return fmt.Errorf("process %d: %w. That is process %d", pid, ErrNotTheService, lock.PID)
	}
	if err := process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("end the service that hangs, process %d: %w", pid, err)
	}
	return nil
}

package service

import (
	"errors"
	"fmt"
	"os"
)

// EndHanging ends process pid if it still holds the lock at lockPath. A service
// that hangs cannot be asked to end. Ending it loses nothing, as in a crash.
func EndHanging(lockPath string, pid int) error {
	// The process is opened first. So even if it ends now and its number is given
	// to another one, this does not end that one.
	process, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer process.Release()
	if lock, err := InspectProcessLock(lockPath); err != nil || !lock.Held || lock.PID != pid || pid == os.Getpid() {
		return err
	}
	if err := process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("end the service that hangs, process %d: %w", pid, err)
	}
	return nil
}

//go:build !windows

package vfs

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/jstar0/codexfold/internal/dirsync"
)

// stateSyncAccess is what a file has to be opened with to be flushed.
const stateSyncAccess = os.O_RDONLY

func checkpointDiskFull(err error) bool { return errors.Is(err, syscall.ENOSPC) }

func replaceStateFile(source string, target string) error {
	dirsync.Step()
	return os.Rename(source, target)
}

func syncStateDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	if err := dirsync.Sync(directory); err != nil {
		_ = directory.Close()
		return fmt.Errorf("sync directory %s: %w", path, err)
	}
	return directory.Close()
}

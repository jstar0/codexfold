//go:build windows

package vfs

import (
	"errors"
	"os"
	"syscall"

	"github.com/jstar0/codexfold/internal/dirsync"
	"github.com/jstar0/codexfold/internal/replacefile"
	"golang.org/x/sys/windows"
)

// stateSyncAccess is what a file has to be opened with to be flushed. Windows
// refuses to flush through a handle that can only read.
const stateSyncAccess = os.O_RDWR

func checkpointDiskFull(err error) bool {
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, windows.ERROR_DISK_FULL) || errors.Is(err, windows.ERROR_HANDLE_DISK_FULL)
}

func replaceStateFile(source string, target string) error {
	dirsync.Step()
	return replacefile.Replace(source, target)
}

func syncStateDirectory(string) error {
	dirsync.Step()
	return nil
}

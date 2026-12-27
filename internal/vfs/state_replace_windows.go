//go:build windows

package vfs

import (
	"os"

	"github.com/jstar0/codexfold/internal/replacefile"
)

// stateSyncAccess is what a file has to be opened with to be flushed. Windows
// refuses to flush through a handle that can only read.
const stateSyncAccess = os.O_RDWR

func replaceStateFile(source string, target string) error {
	return replacefile.Replace(source, target)
}

func syncStateDirectory(string) error { return nil }

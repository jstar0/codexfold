//go:build !cgo

package mountfs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/windows"
)

// Codex creates the folder of the day before every session and expects to be
// told that it is there. Any other answer makes it give up the session.
func TestWindowsErrorsKeepTheirMeaning(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "day")
	if err := os.Mkdir(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	_, missing := os.Open(filepath.Join(root, "missing"))
	_, missingParent := os.Open(filepath.Join(root, "missing", "file"))
	for name, test := range map[string]struct {
		err  error
		want int
	}{
		"folder exists":    {os.Mkdir(directory, 0o700), -fuse.EEXIST},
		"folder not empty": {windows.RemoveDirectory(windows.StringToUTF16Ptr(directory)), -fuse.ENOTEMPTY},
		"file missing":     {missing, -fuse.ENOENT},
		"folder missing":   {missingParent, -fuse.ENOENT},
		"disk full":        {windows.ERROR_DISK_FULL, -fuse.ENOSPC},
		"in use":           {windows.ERROR_SHARING_VIOLATION, -fuse.EBUSY},
		"unknown":          {syscall.Errno(31), -fuse.EIO},
	} {
		if got := fuseResult(errnoFor(test.err)); got != test.want {
			t.Errorf("%s: %v became %d, want %d", name, test.err, got, test.want)
		}
	}
}

//go:build !cgo

package mountfs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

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

// A scanner that opens a file for a moment without sharing it must not make
// Codex fail. Windows reports that with an error of its own, not with EBUSY.
func TestOpenWaitsForAProgramThatDoesNotShare(t *testing.T) {
	native := t.TempDir()
	path := filepath.Join(native, "sessions", "plain.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	core := NewCanonical()
	core.SetNativeRoot(native)
	host := &windowsHost{core: core}
	hold := func() windows.Handle {
		t.Helper()
		held, err := windows.CreateFile(windows.StringToUTF16Ptr(path), windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		return held
	}
	held := hold()
	time.AfterFunc(50*time.Millisecond, func() { _ = windows.CloseHandle(held) })
	result, handle := host.Open("/sessions/plain.jsonl", fuse.O_RDWR)
	if result != 0 {
		t.Fatalf("open = %d, want it to wait", result)
	}
	core.Release(handle)

	held = hold()
	defer windows.CloseHandle(held)
	if result, _ := host.Open("/sessions/plain.jsonl", fuse.O_RDWR); result != -fuse.EBUSY {
		t.Fatalf("open of a file that stays in use = %d, want %d", result, -fuse.EBUSY)
	}
}

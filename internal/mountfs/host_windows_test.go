//go:build !cgo

package mountfs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/vfs"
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

// A program that closes a file goes on before the filesystem has put on the
// disk what was written. If it then opens the file again, that must not fail,
// however long the disk takes.
func TestOpenWaitsForTheWriterThatIsBeingClosed(t *testing.T) {
	fixture, _ := mountFixture(t)
	core := NewCanonical()
	native := t.TempDir()
	if err := os.MkdirAll(filepath.Join(native, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	core.SetNativeRoot(native)
	const name = "/sessions/folded.jsonl"
	if err := core.AddSessionAt("session", name, fixture.sessions["session"]); err != nil {
		t.Fatal(err)
	}
	host := &windowsHost{core: core}
	result, first := host.Open(name, fuse.O_RDWR)
	if result != 0 {
		t.Fatalf("open = %d", result)
	}

	disk := core.handles[first]
	disk.mu.Lock()
	closed := make(chan int, 1)
	go func() { closed <- host.Release(name, first) }()
	for {
		core.mu.RLock()
		_, open := core.handles[first]
		core.mu.RUnlock()
		if !open {
			break
		}
		time.Sleep(time.Millisecond)
	}
	// Longer than an open waits for a writer that stays.
	time.AfterFunc(1500*time.Millisecond, disk.mu.Unlock)
	result, second := host.Open(name, fuse.O_RDWR)
	if result != 0 {
		t.Fatalf("open after a close that takes long = %d, want it to wait", result)
	}
	if result := <-closed; result != 0 {
		t.Fatalf("close = %d", result)
	}
	if result, _ := host.Open(name, fuse.O_RDWR); result != -fuse.EBUSY {
		t.Fatalf("open of a file that stays in use = %d, want %d", result, -fuse.EBUSY)
	}
	if result := host.Release(name, second); result != 0 {
		t.Fatalf("close = %d", result)
	}
	if len(core.closingWriters) != 0 {
		t.Fatalf("writers still closing: %v", core.closingWriters)
	}
}

// The program takes the file for deleted, so what passes is waited for.
func TestADeletionThatWasPromisedIsTriedAgain(t *testing.T) {
	core, _, _, route, _ := namespaceFixture(t)
	attempts := 0
	core.SetSessionDeletionPublisher(func(vfs.SessionState, string) error {
		if attempts++; attempts < 4 {
			return windows.ERROR_DISK_FULL
		}
		return nil
	})
	host := &windowsHost{core: core}
	if result := host.Access(route, fuse.DELETE_OK); result != 0 || attempts != 0 {
		t.Fatalf("asked: %d after %d attempts", result, attempts)
	}
	if result := host.Unlink(route); result != 0 || attempts != 4 {
		t.Fatalf("deleted: %d after %d attempts", result, attempts)
	}
	if result := host.Access(route, fuse.DELETE_OK); result != -fuse.ENOENT {
		t.Fatalf("asked again: %d", result)
	}
}

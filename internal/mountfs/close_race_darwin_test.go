package mountfs

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// macOS tells the mount that a file was closed a moment after the program that
// closed it went on. Deleting or replacing the file at once must work.
func TestAFileCanGoRightAfterItWasClosed(t *testing.T) {
	for what, act := range map[string]func(*Filesystem) syscall.Errno{
		"deleted":  func(f *Filesystem) syscall.Errno { return f.Unlink("/sessions/one.jsonl") },
		"replaced": func(f *Filesystem) syscall.Errno { return f.Rename("/sessions/two.jsonl", "/sessions/one.jsonl") },
	} {
		t.Run(what, func(t *testing.T) {
			native, store := t.TempDir(), t.TempDir()
			if err := errors.Join(os.Mkdir(filepath.Join(native, "sessions"), 0o700), os.Mkdir(filepath.Join(store, "fs"), 0o700)); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"one", "two"} {
				if err := os.WriteFile(filepath.Join(native, "sessions", name+".jsonl"), []byte(name), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			filesystem := NewCanonical()
			filesystem.SetNativeRoot(native)
			if err := filesystem.SetManagedStore(store); err != nil {
				t.Fatal(err)
			}
			// The replacing file was one that had been folded before.
			filesystem.mu.Lock()
			n := filesystem.cloneManagedNamespaceLocked()
			n.Native["/sessions/two.jsonl"] = true
			err := filesystem.publishManagedNamespaceLocked(n)
			filesystem.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			handle, errno := filesystem.Open("/sessions/one.jsonl", os.O_RDONLY)
			if errno != 0 {
				t.Fatal(errno)
			}
			time.AfterFunc(50*time.Millisecond, func() { filesystem.Release(handle) })
			if errno := act(filesystem); errno != 0 {
				t.Fatalf("a file that was just closed cannot be %s: %v", what, errno)
			}
			if got, err := os.ReadFile(filepath.Join(native, "sessions", "one.jsonl")); what == "deleted" && !errors.Is(err, os.ErrNotExist) || what == "replaced" && string(got) != "two" {
				t.Fatalf("one.jsonl holds %q, %v", got, err)
			}
		})
	}
}

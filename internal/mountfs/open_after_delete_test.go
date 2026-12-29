package mountfs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// Whoever has a file open keeps that file when it is deleted or replaced, and
// nobody has to close it first. A new file of the same name is another one.
func TestAnOpenFileOutlivesItsName(t *testing.T) {
	for what, act := range map[string]func(*Filesystem) syscall.Errno{
		"deleted":  func(f *Filesystem) syscall.Errno { return f.Unlink("/sessions/one.jsonl") },
		"replaced": func(f *Filesystem) syscall.Errno { return f.Rename("/sessions/two.jsonl", "/sessions/one.jsonl") },
	} {
		t.Run(what, func(t *testing.T) {
			native := t.TempDir()
			one := filepath.Join(native, "sessions", "one.jsonl")
			write := func(name, content string) {
				t.Helper()
				if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Dir(one), 0o700); err != nil {
				t.Fatal(err)
			}
			write(one, "old")
			write(filepath.Join(native, "sessions", "two.jsonl"), "new")
			filesystem := NewCanonical()
			filesystem.SetNativeRoot(native)
			holder, errno := filesystem.Open("/sessions/one.jsonl", os.O_RDWR)
			if errno != 0 {
				t.Fatal(errno)
			}
			if errno := act(filesystem); errno != 0 {
				t.Fatalf("a file that a program has open cannot be %s: %v", what, errno)
			}
			if what == "deleted" {
				write(one, "new")
			}
			if n, errno := filesystem.Write(holder, []byte("O"), 0); errno != 0 || n != 1 {
				t.Fatalf("write %d bytes to the open file: %v", n, errno)
			}
			got := make([]byte, 8)
			if n, errno := filesystem.Read(holder, got, 0); errno != 0 || string(got[:n]) != "Old" {
				t.Fatalf("the open file holds %q: %v", got[:n], errno)
			}
			if got, err := os.ReadFile(one); err != nil || string(got) != "new" {
				t.Fatalf("the new file holds %q: %v", got, err)
			}
			// The one still open is no reason to keep the new file either.
			if errno := filesystem.Unlink("/sessions/one.jsonl"); errno != 0 {
				t.Fatalf("delete the new file: %v", errno)
			}
			if errno := filesystem.Release(holder); errno != 0 {
				t.Fatal(errno)
			}
		})
	}
}

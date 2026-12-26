package mountfs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Windows says a file is deleted before the mount hears that it was closed, so
// one that still seems open has to go all the same.
func TestOpenNativeFileKeepsNeitherItsNameNorItsPlace(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "sessions")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	if err := filesystem.SetManagedStore(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("deleted.jsonl", "deleted")
	write("replaced.jsonl", "replaced")
	write("new.jsonl", "new")
	open := func(name string) uint64 {
		t.Helper()
		handle, errno := filesystem.Open("/sessions/"+name, os.O_RDONLY)
		if errno != 0 {
			t.Fatalf("open %s: %v", name, errno)
		}
		t.Cleanup(func() { filesystem.Release(handle) })
		return handle
	}
	deleted, replaced := open("deleted.jsonl"), open("replaced.jsonl")
	if errno := filesystem.Unlink("/sessions/deleted.jsonl"); errno != 0 {
		t.Fatalf("delete: %v", errno)
	}
	if _, err := os.Lstat(filepath.Join(directory, "deleted.jsonl")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file is still there: %v", err)
	}
	if errno := filesystem.Rename("/sessions/new.jsonl", "/sessions/replaced.jsonl"); errno != 0 {
		t.Fatalf("replace: %v", errno)
	}
	if got, err := os.ReadFile(filepath.Join(directory, "replaced.jsonl")); err != nil || string(got) != "new" {
		t.Fatalf("the replaced file holds %q (%v)", got, err)
	}
	for handle, want := range map[uint64]string{deleted: "deleted", replaced: "replaced"} {
		buffer := make([]byte, 20)
		if n, errno := filesystem.Read(handle, buffer, 0); errno != 0 || string(buffer[:n]) != want {
			t.Fatalf("the open file holds %q (%v), want %q", buffer[:n], errno, want)
		}
	}
}

// A program that lets nobody delete the file, such as a virus scanner, is
// waited for.
func TestDeletionWaitsForAnotherProgram(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "sessions", "file.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	other, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { _ = other.Close() })
	if errno := filesystem.Unlink("/sessions/file.jsonl"); errno != 0 {
		t.Fatalf("delete: %v", errno)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the file is still there: %v", err)
	}
}

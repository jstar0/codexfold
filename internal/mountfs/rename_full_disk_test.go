package mountfs

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// fillDiskOnceRenamed renames from to target, and from then on nothing fits on
// the disk any more.
func fillDiskOnceRenamed(t *testing.T, f *Filesystem, from, target string, place func(source, target string) error) syscall.Errno {
	t.Helper()
	write := writeNamespaceData
	t.Cleanup(func() { writeNamespaceData = write })
	return f.importNative(from, target, func(source, target string) error {
		err := place(source, target)
		writeNamespaceData = func(*os.File, []byte) (int, error) { return 0, syscall.ENOSPC }
		return err
	}, false)
}

func startAgain(t *testing.T, f *Filesystem, store, native, route string) *Filesystem {
	t.Helper()
	again := NewCanonical()
	again.SetNativeRoot(native)
	if err := again.SetManagedStore(store); err != nil {
		t.Fatalf("the service does not start any more: %v", err)
	}
	t.Cleanup(func() { again.CloseSessions() })
	if err := again.AddSessionAt("user-thread", route, f.sessions["user-thread"]); err != nil {
		t.Fatal(err)
	}
	return again
}

// The note that a rename is under way finds the file by what it holds. A note
// that stayed after the rename stopped every later start as soon as a program
// wrote to the file again.
func TestARenameIsFinishedOnAFullDisk(t *testing.T) {
	f, store, native, route, _ := namespaceFixture(t)
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.rewritten"
	namespaceWriteTemporary(t, f, temporary, []byte("{\"new\":true}\n"))
	if errno := fillDiskOnceRenamed(t, f, temporary, route, renameNative); errno != 0 {
		t.Fatal(errno)
	}
	want := []byte("{\"new\":true}\n{\"more\":true}\n")
	if err := os.WriteFile(nativePathFromRoot(native, route), want, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := namespaceRead(t, startAgain(t, f, store, native, route), route); !bytes.Equal(got, want) {
		t.Errorf("after the start: %q", got)
	}
	noNamespaceLeftovers(t, store)
}

func TestARenameThatFailsOnAFullDiskLeavesNoNote(t *testing.T) {
	f, store, native, route, original := namespaceFixture(t)
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.rewritten"
	namespaceWriteTemporary(t, f, temporary, []byte("{\"new\":true}\n"))
	failing := func(string, string) error { return syscall.EACCES }
	if errno := fillDiskOnceRenamed(t, f, temporary, route, failing); errno != syscall.EACCES {
		t.Fatal(errno)
	}
	if got := namespaceRead(t, f, route); !bytes.Equal(got, original) {
		t.Errorf("after the failed rename: %q", got)
	}
	// The program goes on with its own file.
	want := []byte("{\"new\":true}\n{\"more\":true}\n")
	if err := os.WriteFile(nativePathFromRoot(native, temporary), want, 0o600); err != nil {
		t.Fatal(err)
	}
	again := startAgain(t, f, store, native, route)
	if got := namespaceRead(t, again, route); !bytes.Equal(got, original) {
		t.Errorf("after the start: %q", got)
	}
	if got := namespaceRead(t, again, temporary); !bytes.Equal(got, want) {
		t.Errorf("the file of the program: %q", got)
	}
	noNamespaceLeftovers(t, store)
}

// Without room for both notes nothing is renamed, and the program is told.
func TestARenameWithoutRoomIsRefused(t *testing.T) {
	f, store, native, route, original := namespaceFixture(t)
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.rewritten"
	namespaceWriteTemporary(t, f, temporary, []byte("{\"new\":true}\n"))
	write := writeNamespaceData
	t.Cleanup(func() { writeNamespaceData = write })
	writeNamespaceData = func(*os.File, []byte) (int, error) { return 0, syscall.ENOSPC }
	if errno := f.Rename(temporary, route); errno != syscall.ENOSPC {
		t.Fatal(errno)
	}
	if _, err := os.Lstat(nativePathFromRoot(native, temporary)); err != nil {
		t.Error(err)
	}
	if got := namespaceRead(t, startAgain(t, f, store, native, route), route); !bytes.Equal(got, original) {
		t.Errorf("after the start: %q", got)
	}
	noNamespaceLeftovers(t, store)
}

func noNamespaceLeftovers(t *testing.T, store string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(store, "fs", ".namespace-*"))
	if err != nil || len(left) > 0 {
		t.Errorf("left behind: %v %v", left, err)
	}
}

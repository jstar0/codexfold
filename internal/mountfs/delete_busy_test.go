package mountfs

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

// Deleting a file must not depend on what CodexFold does with its store at that
// moment. The file is gone at once and stays gone after a restart, also while
// its original has not been removed yet, and the store hears of it later.
func TestDeletingWhileTheStoreIsBusy(t *testing.T) {
	for what, busy := range map[string]error{"its lock is taken": storage.ErrOperationLockHeld, "the state has just changed": vfs.ErrSessionDeletionBusy} {
		t.Run(what, func(t *testing.T) {
			filesystem, store, native, route, source := namespaceFixture(t)
			original := nativePathFromRoot(native, route)
			if err := os.WriteFile(original, source, 0o600); err != nil {
				t.Fatal(err)
			}
			filesystem.SetSessionDeletionPublisher(func(vfs.SessionState, string) error { return busy })
			reader, errno := filesystem.Open(route, os.O_RDONLY)
			if errno != 0 {
				t.Fatal(errno)
			}
			if errno := filesystem.Unlink(route); errno != 0 {
				t.Fatalf("delete: %v", errno)
			}
			gone := func() {
				t.Helper()
				if _, errno := filesystem.Getattr(route); errno != syscall.ENOENT {
					t.Fatalf("the deleted file is still there: %v", errno)
				}
				if names, errno := filesystem.ReadDir(filepath.Dir(route)); errno != 0 || len(names) != 0 {
					t.Fatalf("the folder lists %v %v", names, errno)
				}
				if !filesystem.DeletionsWaiting() {
					t.Fatal("nobody remembers to tell the store")
				}
			}
			gone()
			got := make([]byte, len(source))
			if n, errno := filesystem.Read(reader, got, 0); errno != 0 || string(got[:n]) != string(source) {
				t.Fatalf("whoever had it open reads %d bytes: %v", n, errno)
			}
			if errno := filesystem.Release(reader); errno != 0 {
				t.Fatal(errno)
			}

			filesystem = NewCanonical()
			filesystem.SetNativeRoot(native)
			if err := filesystem.SetManagedStore(store); err != nil {
				t.Fatal(err)
			}
			gone()

			if err := filesystem.RetireReplacedFiles(t.Context()); err != nil {
				t.Fatal(err)
			}
			deletion, err := vfs.LoadSessionDeletion(store, "user-thread")
			if err != nil || deletion.Route != route {
				t.Fatalf("the store was told %q: %v", deletion.Route, err)
			}
			if err := filesystem.HideDeletedSessionAt(deletion.SessionID, deletion.Route); err != nil {
				t.Fatal(err)
			}
			if filesystem.DeletionsWaiting() {
				t.Fatal("it is still waiting")
			}

			// The name is free for another file.
			if err := os.Remove(original); err != nil {
				t.Fatal(err)
			}
			namespaceWriteTemporary(t, filesystem, route, []byte("new\n"))
			if got := namespaceRead(t, filesystem, route); string(got) != "new\n" {
				t.Fatalf("the new file reads %q", got)
			}
		})
	}
}

func TestDeletingAnOpenFileOnMacOSWhileTheStoreIsBusy(t *testing.T) {
	filesystem, _, _, route, source := namespaceFixture(t)
	filesystem.SetSessionDeletionPublisher(func(vfs.SessionState, string) error { return storage.ErrOperationLockHeld })
	reader, errno := filesystem.Open(route, os.O_RDONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	// FSKit renames an open file first, and deletes it once it is closed.
	aside := filepath.Dir(route) + "/.nfs.1"
	if errno := filesystem.Rename(route, aside); errno != 0 {
		t.Fatalf("rename: %v", errno)
	}
	if _, errno := filesystem.Getattr(route); errno != syscall.ENOENT {
		t.Fatalf("the deleted file is still there: %v", errno)
	}
	got := make([]byte, len(source))
	if n, errno := filesystem.Read(reader, got, 0); errno != 0 || string(got[:n]) != string(source) {
		t.Fatalf("whoever had it open reads %d bytes: %v", n, errno)
	}
	if errno := filesystem.Release(reader); errno != 0 {
		t.Fatal(errno)
	}
	if errno := filesystem.Unlink(aside); errno != 0 {
		t.Fatalf("delete: %v", errno)
	}
	if !filesystem.DeletionsWaiting() {
		t.Fatal("nobody remembers to tell the store")
	}
}

func TestDeletingAFileThatIsBeingUnfoldedWaits(t *testing.T) {
	filesystem, _, _, route, _ := namespaceFixture(t)
	calls := 0
	filesystem.SetSessionDeletionPublisher(func(vfs.SessionState, string) error {
		if calls++; calls < 4 {
			return errors.Join(syscall.EAGAIN, storage.ErrOperationLockHeld)
		}
		return nil
	})
	if errno := filesystem.Unlink(route); errno != 0 || calls != 4 {
		t.Fatalf("delete after %d attempts: %v", calls, errno)
	}
	if filesystem.DeletionsWaiting() {
		t.Fatal("the store has been told")
	}
}

func TestADeletionThatFailsLeavesTheFile(t *testing.T) {
	filesystem, _, _, route, source := namespaceFixture(t)
	filesystem.SetSessionDeletionPublisher(func(vfs.SessionState, string) error { return errors.New("broken") })
	if errno := filesystem.Unlink(route); errno != syscall.EIO {
		t.Fatalf("delete: %v", errno)
	}
	if got := namespaceRead(t, filesystem, route); string(got) != string(source) {
		t.Fatal("the file has changed")
	}
}

// A name that was deleted and is used again must be there for the program that
// creates it, whatever the background work does in between.
func TestCreatingAFileWithADeletedNameNeverFails(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	const name = "/sessions/a.jsonl"
	if err := filesystem.HideDeletedSessionAt("deleted", name); err != nil {
		t.Fatal(err)
	}
	takenBack := 0
	nameReused = func() {
		if takenBack++; takenBack <= 3 {
			if err := filesystem.FoldNativeReplacements(t.Context(), nil); err != nil {
				t.Error(err)
			}
		}
	}
	defer func() { nameReused = nil }()
	handle, errno := filesystem.Open(name, os.O_RDONLY|os.O_CREATE)
	if errno != 0 || takenBack != 4 {
		t.Fatalf("create, after the name was taken back %d times: %v", takenBack, errno)
	}
	if errno := filesystem.Release(handle); errno != 0 {
		t.Fatal(errno)
	}
	if _, errno := filesystem.Getattr(name); errno != 0 {
		t.Fatal(errno)
	}
}

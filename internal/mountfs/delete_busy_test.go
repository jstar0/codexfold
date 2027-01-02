package mountfs

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/jstar0/codexfold/internal/dirsync"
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
				if names, errno := filesystem.ReadDir(path.Dir(route)); errno != 0 || len(names) != 0 {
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
	aside := path.Dir(route) + "/.nfs.1"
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

// Windows asks before it deletes, and the answer is the last thing that the
// program hears.
func TestAskingWhetherAFileCanBeDeleted(t *testing.T) {
	filesystem, _, _, route, source := namespaceFixture(t)
	if errno := filesystem.CanUnlink(route); errno != syscall.EPERM {
		t.Fatalf("without anything that records it: %v", errno)
	}
	filesystem.SetSessionDeletionPublisher(func(vfs.SessionState, string) error { return nil })
	full := error(syscall.ENOSPC)
	filesystem.SetSessionDeletionRoom(func(string) error { return full })
	if errno := filesystem.CanUnlink(route); errno != syscall.ENOSPC {
		t.Fatalf("on a full disk: %v", errno)
	}
	full = nil
	if errno := filesystem.CanUnlink(route); errno != 0 {
		t.Fatal(errno)
	}
	if got := namespaceRead(t, filesystem, route); string(got) != string(source) {
		t.Fatal("asking has changed the file")
	}
	if errno := filesystem.CanUnlink(path.Dir(route)); errno != 0 {
		t.Fatalf("a folder: %v", errno)
	}
	if errno := filesystem.CanUnlink(route + ".none"); errno != syscall.ENOENT {
		t.Fatalf("a file that is not there: %v", errno)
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

// CodexFold is killed at any moment while the last changes of a replaced file are
// saved. Nobody opens that file again, and still it can be deleted.
func TestAReplacedFileIsDeletedAfterACrashAtAnyMoment(t *testing.T) {
	filesystem, store, native, route, source := namespaceFixture(t)
	writer, errno := filesystem.Open(route, os.O_RDWR)
	if errno != 0 {
		t.Fatal(errno)
	}
	if _, errno := filesystem.Write(writer, []byte("before\n"), int64(len(source))); errno != 0 {
		t.Fatal(errno)
	}
	replacement := path.Dir(route) + "/.new"
	namespaceWriteTemporary(t, filesystem, replacement, []byte("new\n"))
	if errno := filesystem.Rename(replacement, route); errno != 0 {
		t.Fatal(errno)
	}

	var moments []string
	aside := t.TempDir()
	stop := dirsync.Watch(func() {
		moment := filepath.Join(aside, strconv.Itoa(len(moments)))
		if err := copyStore(moment, store); err != nil {
			t.Error(err)
		}
		moments = append(moments, moment)
	})
	_, first := filesystem.Write(writer, []byte("X"), 3)
	_, second := filesystem.Write(writer, []byte("after\n"), int64(len(source))+7)
	third := filesystem.Release(writer)
	stop()
	if first != 0 || second != 0 || third != 0 || len(moments) < 5 {
		t.Fatalf("%v %v %v, %d moments", first, second, third, len(moments))
	}
	if err := filesystem.CloseSessions(); err != nil {
		t.Fatal(err)
	}

	for number, moment := range moments {
		if err := errors.Join(os.RemoveAll(store), copyStore(store, moment)); err != nil {
			t.Fatal(err)
		}
		restarted := NewCanonical()
		restarted.SetNativeRoot(native)
		if err := restarted.SetManagedStore(store); err != nil {
			t.Fatal(err)
		}
		if err := restarted.RetireReplacedFiles(t.Context()); err != nil {
			t.Errorf("moment %d of %d: %v", number+1, len(moments), err)
			continue
		}
		if _, err := vfs.LoadSessionDeletion(store, "user-thread"); err != nil {
			t.Errorf("moment %d of %d: %v", number+1, len(moments), err)
		}
		if got := namespaceRead(t, restarted, route); string(got) != "new\n" {
			t.Errorf("moment %d of %d: the new file reads %q", number+1, len(moments), got)
		}
	}
}

func copyStore(to, from string) error {
	return filepath.WalkDir(from, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(from, name)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(filepath.Join(to, relative), 0o700)
		}
		var data []byte
		// Windows lets nobody read a file that is locked, and a lock does not
		// outlive a crash.
		if extension := filepath.Ext(name); extension != ".lease" && extension != ".lock" {
			if data, err = os.ReadFile(name); err != nil {
				return err
			}
		}
		return os.WriteFile(filepath.Join(to, relative), data, 0o600)
	})
}

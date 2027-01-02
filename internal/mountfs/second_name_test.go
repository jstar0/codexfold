package mountfs

import (
	"bytes"
	"context"
	"os"
	"path"
	"runtime"
	"syscall"
	"testing"

	"github.com/jstar0/codexfold/internal/vfs"
)

func linkFixture(t *testing.T) (f *Filesystem, store, native, folded, file string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("files have no identity here")
	}
	f, store, native, folded, _ = namespaceFixture(t)
	f.SetSessionDeletionPublisher(func(vfs.SessionState, string) error { return nil })
	file = path.Dir(folded) + "/.new-file"
	namespaceWriteTemporary(t, f, file, []byte("new\n"))
	return f, store, native, folded, file
}

func TestAFileGetsASecondName(t *testing.T) {
	f, _, _, folded, file := linkFixture(t)
	second := path.Dir(folded) + "/second.jsonl"
	if errno := f.Link(file, second); errno != 0 {
		t.Fatal(errno)
	}
	// Both names are the same file.
	h, errno := f.Open(second, os.O_WRONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	if _, errno := f.Write(h, []byte("more\n"), 4); errno != 0 {
		t.Fatal(errno)
	}
	f.Release(h)
	for _, name := range []string{file, second} {
		if got := namespaceRead(t, f, name); string(got) != "new\nmore\n" {
			t.Errorf("%s: %q", name, got)
		}
		if a, errno := f.Getattr(name); errno != 0 || a.Names != 2 {
			t.Errorf("%s: %d names, %v", name, a.Names, errno)
		}
	}
	original := namespaceRead(t, f, folded)
	for _, refused := range []struct {
		old, new string
		want     syscall.Errno
	}{
		{file, second, syscall.EEXIST},
		{file, file, syscall.EEXIST},
		{file, folded, syscall.EEXIST},
		{file, path.Dir(folded), syscall.EEXIST},
		{file, "/elsewhere", syscall.EPERM},
		{file, path.Dir(folded) + "/.nfs.1", syscall.EPERM},
		{folded, path.Dir(folded) + "/third", syscall.EPERM},
		{path.Dir(folded), "/sessions/folder", syscall.EPERM},
		{"/sessions/missing", "/sessions/third", syscall.ENOENT},
		{file, "/sessions/missing/third", syscall.ENOENT},
	} {
		if errno := f.Link(refused.old, refused.new); errno != refused.want {
			t.Errorf("%s as %s: %v, want %v", refused.old, refused.new, errno, refused.want)
		}
	}
	if !bytes.Equal(namespaceRead(t, f, folded), original) {
		t.Error("the folded file changed")
	}
	if errno := f.Unlink(file); errno != 0 {
		t.Fatal(errno)
	}
	if got := namespaceRead(t, f, second); string(got) != "new\nmore\n" {
		t.Errorf("without its first name: %q", got)
	}
}

// A folded session is deleted and comes back under its name from a file that was
// written next to it: Codex does this when it compresses one and goes on with it.
func TestASecondNameTakesThePlaceOfADeletedSession(t *testing.T) {
	f, store, native, folded, file := linkFixture(t)
	if errno := f.Unlink(folded); errno != 0 {
		t.Fatal(errno)
	}
	if errno := f.Link(file, folded); errno != 0 {
		t.Fatal(errno)
	}
	if errno := f.Link(file, folded); errno != syscall.EEXIST {
		t.Errorf("once more: %v", errno)
	}
	if got := namespaceRead(t, f, file); string(got) != "new\n" {
		t.Errorf("its first name: %q", got)
	}
	if errno := f.Unlink(file); errno != 0 {
		t.Fatal(errno)
	}
	restarted := NewCanonical()
	restarted.SetNativeRoot(native)
	if err := restarted.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restarted.CloseSessions() })
	for _, filesystem := range []*Filesystem{f, restarted} {
		if got := namespaceRead(t, filesystem, folded); string(got) != "new\n" {
			t.Errorf("%q", got)
		}
	}
	// And it is folded like any other.
	if err := restarted.FoldNativeReplacements(context.Background(), namespacePrepare(t, store)); err != nil {
		t.Fatal(err)
	}
	if got := namespaceRead(t, restarted, folded); string(got) != "new\n" {
		t.Errorf("folded: %q", got)
	}
	if _, err := os.Lstat(nativePathFromRoot(native, folded)); !os.IsNotExist(err) {
		t.Errorf("not folded: %v", err)
	}
}

// The service was killed while a file got the name of a deleted session. It is
// there under both names or under its first one only, never under none.
func TestASecondNameSurvivesAKill(t *testing.T) {
	for _, linked := range []bool{false, true} {
		f, store, native, folded, file := linkFixture(t)
		// The first name was that of a folded session once as well.
		first := path.Dir(folded) + "/first.jsonl"
		if errno := f.Rename(folded, first); errno != 0 {
			t.Fatal(errno)
		}
		if errno := f.Rename(file, first); errno != 0 {
			t.Fatal(errno)
		}
		info, err := os.Lstat(nativePathFromRoot(native, first))
		if err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		n := f.cloneManagedNamespaceLocked()
		n.Move = &nativeRenameIntent{Source: first, Target: folded, ObjectID: fileObjectIdentity(info)}
		err = f.publishManagedNamespaceLocked(n)
		f.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if linked {
			if err := os.Link(nativePathFromRoot(native, first), nativePathFromRoot(native, folded)); err != nil {
				t.Fatal(err)
			}
		}
		restarted := NewCanonical()
		restarted.SetNativeRoot(native)
		if err := restarted.SetManagedStore(store); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = restarted.CloseSessions() })
		if err := restarted.HideDeletedSessionAt("user-thread", first); err != nil {
			t.Fatal(err)
		}
		if got := namespaceRead(t, restarted, first); string(got) != "new\n" {
			t.Errorf("linked %t, its first name: %q", linked, got)
		}
		if !linked {
			if errno := restarted.Link(first, folded); errno != 0 {
				t.Errorf("the next try: %v", errno)
			}
		}
		if got := namespaceRead(t, restarted, folded); string(got) != "new\n" {
			t.Errorf("linked %t, its second name: %q", linked, got)
		}
	}
}

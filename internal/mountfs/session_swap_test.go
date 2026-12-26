package mountfs

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/vfs"
)

// loadAgain is what the service does when the pack or the state of a session
// changed: it opens the session from the store and mounts it in place of the
// one it has.
func loadAgain(t *testing.T, store string) *vfs.Session {
	t.Helper()
	states, err := vfs.DiscoverSessionStates(store)
	if err != nil || len(states) != 1 {
		t.Fatalf("states = %v, %v", states, err)
	}
	manifest, err := fold.LoadManifestPath(states[0].ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	session, err := vfs.OpenSession(context.Background(), vfs.SessionOptions{
		Root: store, ManifestPath: states[0].ManifestPath, Manifest: manifest,
		Reader: &namespaceObjectReader{loose: fold.NewObjectStore(store)}, NativeSnapshot: states[0].NativeSnapshot,
	})
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// A program can change a file at any moment while the service mounts it again.
// Nobody may read what was there before the change, and the next change must not
// be made to it.
func TestChangesSurviveMountingTheSessionAgain(t *testing.T) {
	change := func(t *testing.T, f *Filesystem, handle uint64) {
		t.Helper()
		if errno := f.Truncate(handle, 100); errno != 0 {
			t.Fatal(errno)
		}
		if n, errno := f.Write(handle, []byte("XYZ"), 10); n != 3 || errno != 0 {
			t.Fatal(n, errno)
		}
	}
	open := func(t *testing.T, f *Filesystem, route string) uint64 {
		t.Helper()
		handle, errno := f.Open(route, os.O_RDWR)
		if errno != 0 {
			t.Fatal(errno)
		}
		return handle
	}
	for name, mountAgain := range map[string]func(*testing.T, *Filesystem, string, string){
		"changed after it was loaded, before it was mounted": func(t *testing.T, f *Filesystem, store, route string) {
			loaded := loadAgain(t, store)
			handle := open(t, f, route)
			change(t, f, handle)
			f.Release(handle)
			if err := f.UpsertSessionAt("user-thread", route, loaded); err != nil {
				t.Fatal(err)
			}
		},
		"changed through a file opened before": func(t *testing.T, f *Filesystem, store, route string) {
			handle := open(t, f, route)
			if err := f.UpsertSessionAt("user-thread", route, loadAgain(t, store)); err != nil {
				t.Fatal(err)
			}
			change(t, f, handle)
			f.Release(handle)
		},
		"changed while it was loaded again after a failed read": func(t *testing.T, f *Filesystem, store, route string) {
			handle := open(t, f, route)
			loaded := loadAgain(t, store)
			f.SetSessionLoader(func(string) (*vfs.Session, error) { return loaded, nil })
			f.invalidateSession("user-thread")
			if _, _, errno := f.loadSessionForPath("user-thread"); errno != 0 {
				t.Fatal(errno)
			}
			change(t, f, handle)
			f.Release(handle)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f, store, _, route, original := namespaceFixture(t)
			want := bytes.Clone(original[:100])
			copy(want[10:], "XYZ")
			mountAgain(t, f, store, route)
			if got := namespaceRead(t, f, route); !bytes.Equal(got, want) {
				t.Errorf("read %d bytes of the old file, want the %d changed ones", len(got), len(want))
			}
			handle := open(t, f, route)
			if n, errno := f.Write(handle, []byte("again"), 50); n != 5 || errno != 0 {
				t.Fatal(n, errno)
			}
			f.Release(handle)
			copy(want[50:], "again")
			if err := f.UpsertSessionAt("user-thread", route, loadAgain(t, store)); err != nil {
				t.Fatal(err)
			}
			if got := namespaceRead(t, f, route); !bytes.Equal(got, want) {
				t.Errorf("%d bytes in the store, want %d, or other ones", len(got), len(want))
			}
		})
	}
}

package mountfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/vfs"
)

const reloadRoute = "/sessions/2026/01/02/file.bin"

// packReader is one generation of packed objects: it can be closed, and it may
// not hold an object that a later generation holds.
type packReader struct {
	objects mountReader
	closed  atomic.Bool
}

func (r *packReader) ReadAt(ctx context.Context, ref fold.ObjectRef, p []byte, offset int64) (int, error) {
	if r.closed.Load() {
		return 0, errors.New("read from a closed pack")
	}
	if _, ok := r.objects[ref.SHA256]; !ok {
		return 0, errors.New("object is not packed")
	}
	return r.objects.ReadAt(ctx, ref, p, offset)
}

func (r *packReader) Close() error {
	if r.closed.Swap(true) {
		return errors.New("pack closed twice")
	}
	return nil
}

// reloadFixture mounts one folded file. load opens the same file once more from
// disk, as the service does when there is a new pack.
func reloadFixture(t *testing.T, source []byte) (filesystem *Filesystem, first *packReader, load func() (*vfs.Session, *packReader, error)) {
	t.Helper()
	store := t.TempDir()
	sum := sha256.Sum256(source)
	digest := hex.EncodeToString(sum[:])
	manifest := fold.Manifest{
		Version: fold.ManifestVersion, Kind: fold.ManifestKind,
		Session: fold.ManifestSession{ID: "file-1", RolloutPath: filepath.Join(store, "native")},
		Source:  fold.ManifestSource{Bytes: int64(len(source)), SHA256: digest},
		Parts:   []fold.Part{{Kind: fold.PartResidual, Object: fold.ObjectRef{SHA256: digest, RawBytes: int64(len(source))}}},
	}
	manifestPath := fold.ManifestPath(store, "file-1")
	persistMountManifestFixture(t, manifestPath, manifest)
	native := vfs.NativeFile{Path: filepath.Join(store, "fs", "snapshots", "file-1", "native.jsonl"), Bytes: int64(len(source)), SHA256: digest}
	if err := errors.Join(os.MkdirAll(filepath.Dir(native.Path), 0o700), os.WriteFile(native.Path, source, 0o600)); err != nil {
		t.Fatal(err)
	}
	load = func() (*vfs.Session, *packReader, error) {
		reader := &packReader{objects: mountReader{digest: source}}
		session, err := vfs.OpenSession(t.Context(), vfs.SessionOptions{Root: store, ManifestPath: manifestPath, Manifest: manifest, Reader: reader, NativeSnapshot: native})
		return session, reader, err
	}
	filesystem = NewCanonical()
	session, first, err := load()
	if err != nil {
		t.Fatal(err)
	}
	if err := filesystem.AddSessionAtOwned("file-1", reloadRoute, session, first); err != nil {
		t.Fatal(err)
	}
	return filesystem, first, load
}

func reload(t *testing.T, filesystem *Filesystem, session *vfs.Session, reader *packReader, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if err := filesystem.UpsertSessionAtOwned("file-1", reloadRoute, session, reader); err != nil {
		t.Fatal(err)
	}
}

func openRoute(t *testing.T, filesystem *Filesystem, flags int) uint64 {
	t.Helper()
	handle, errno := filesystem.Open(reloadRoute, flags)
	if errno != 0 {
		t.Fatalf("open: %v", errno)
	}
	t.Cleanup(func() { filesystem.Release(handle) }) // Windows deletes no open file
	return handle
}

func wantRouteContent(t *testing.T, filesystem *Filesystem, handle uint64, want []byte) {
	t.Helper()
	got := make([]byte, len(want)+10)
	n, errno := filesystem.Read(handle, got, 0)
	if errno != 0 || !bytes.Equal(got[:n], want) {
		t.Fatalf("read %q, %v; want %q", got[:n], errno, want)
	}
}

// The service loads every file again when there is a new pack, while programs go
// on using them. Whatever the moment, a write is there for everyone at once.
func TestReloadingAFileNeverHidesAWrite(t *testing.T) {
	source := []byte("the same long output appears in every session\n")
	changed := bytes.Replace(source, []byte("long"), []byte("XYZ!"), 1)
	at := int64(bytes.Index(source, []byte("long")))
	for _, appended := range []bool{false, true} {
		want, offset, data := changed, at, []byte("XYZ!")
		if appended {
			data, offset = []byte("one more line\n"), int64(len(source))
			want = append(bytes.Clone(source), data...)
		}
		write := func(t *testing.T, filesystem *Filesystem, handle uint64) {
			t.Helper()
			if n, errno := filesystem.Write(handle, data, offset); errno != 0 || n != len(data) {
				t.Fatalf("write %d, %v", n, errno)
			}
		}
		name := map[bool]string{false: "overwrite", true: "append"}[appended]

		t.Run(name+" between loading and showing", func(t *testing.T) {
			filesystem, _, load := reloadFixture(t, source)
			reader := openRoute(t, filesystem, os.O_RDONLY)
			session, pack, err := load()
			writer := openRoute(t, filesystem, os.O_WRONLY)
			write(t, filesystem, writer)
			if errno := filesystem.Release(writer); errno != 0 {
				t.Fatal(errno)
			}
			reload(t, filesystem, session, pack, err)
			wantRouteContent(t, filesystem, openRoute(t, filesystem, os.O_RDONLY), want)
			wantRouteContent(t, filesystem, reader, want)
			if attr, errno := filesystem.Getattr(reloadRoute); errno != 0 || attr.Size != int64(len(want)) {
				t.Fatalf("size %d, %v; want %d", attr.Size, errno, len(want))
			}
			// And the next write builds on it.
			second := openRoute(t, filesystem, os.O_RDWR)
			if _, errno := filesystem.Write(second, []byte("T"), 0); errno != 0 {
				t.Fatalf("write after reloading: %v", errno)
			}
			wantRouteContent(t, filesystem, reader, append([]byte("T"), want[1:]...))
		})

		t.Run(name+" through a file opened before", func(t *testing.T) {
			filesystem, first, load := reloadFixture(t, source)
			writer := openRoute(t, filesystem, os.O_RDWR)
			session, pack, err := load()
			reload(t, filesystem, session, pack, err)
			// What was not packed yet is only in the new pack once the loose
			// copy is gone.
			first.objects = mountReader{}
			write(t, filesystem, writer)
			wantRouteContent(t, filesystem, writer, want)
			wantRouteContent(t, filesystem, openRoute(t, filesystem, os.O_RDONLY), want)
			if errno := filesystem.TruncatePath(reloadRoute, 3); errno != 0 {
				t.Fatalf("truncate while another program has it open: %v", errno)
			}
			wantRouteContent(t, filesystem, writer, want[:3])
		})
	}
}

// A pack may only go once nobody reads from it any more, and then it has to.
func TestReloadingClosesTheOldPackOnce(t *testing.T) {
	source := []byte("content of the file\n")
	filesystem, first, load := reloadFixture(t, source)
	reader := openRoute(t, filesystem, os.O_RDONLY)
	writer := openRoute(t, filesystem, os.O_WRONLY)
	packs := []*packReader{first}
	for range 3 {
		session, pack, err := load()
		reload(t, filesystem, session, pack, err)
		packs = append(packs, pack)
	}
	wantRouteContent(t, filesystem, reader, source)
	for i, pack := range packs[:3] {
		if !pack.closed.Load() {
			t.Fatalf("pack %d is still open although nobody reads from it", i)
		}
	}
	if packs[3].closed.Load() {
		t.Fatal("the pack in use was closed")
	}
	if err := filesystem.RemoveSession("file-1"); err != nil {
		t.Fatal(err)
	}
	// Removed from the mount, but still open.
	wantRouteContent(t, filesystem, reader, source)
	if n, errno := filesystem.Write(writer, []byte("C"), 0); errno != 0 || n != 1 {
		t.Fatalf("write to a file still open: %v", errno)
	}
	for _, handle := range []uint64{reader, writer} {
		if errno := filesystem.Release(handle); errno != 0 {
			t.Fatal(errno)
		}
	}
	if !packs[3].closed.Load() {
		t.Fatal("the last pack is still open")
	}
}

// The same at whatever moment it happens to be: every write is read back at
// once, by a file opened now and by one opened long ago, while the file is
// loaded again all the time.
func TestReloadingAllTheTimeWhileAFileIsUsed(t *testing.T) {
	for round := range 20 {
		want := bytes.Repeat([]byte("a line of the file\n"), 50)
		filesystem, _, load := reloadFixture(t, bytes.Clone(want))
		stop, done := make(chan struct{}), make(chan error, 1)
		go func() {
			for {
				select {
				case <-stop:
					done <- nil
					return
				default:
				}
				session, pack, err := load()
				if errors.Is(err, vfs.ErrWriterBusy) {
					continue // the next round tries again
				}
				if err != nil {
					done <- err
					return
				}
				if err := filesystem.UpsertSessionAtOwned("file-1", reloadRoute, session, pack); err != nil {
					done <- err
					return
				}
			}
		}()
		old := openRoute(t, filesystem, os.O_RDONLY)
		for i := range 10 {
			data, offset := []byte{'A' + byte(i), 'Z'}, (round*37+i*91)%len(want)
			if i%3 == round%3 {
				offset = len(want)
			}
			want = append(want[:offset], append(bytes.Clone(data), want[min(offset+2, len(want)):]...)...)
			writer := openRoute(t, filesystem, os.O_WRONLY)
			if n, errno := filesystem.Write(writer, data, int64(offset)); errno != 0 || n != 2 {
				t.Fatalf("write %d, %v", n, errno)
			}
			wantRouteContent(t, filesystem, old, want)
			if errno := filesystem.Release(writer); errno != 0 {
				t.Fatal(errno)
			}
			reader := openRoute(t, filesystem, os.O_RDONLY)
			wantRouteContent(t, filesystem, reader, want)
			if errno := filesystem.Release(reader); errno != 0 {
				t.Fatal(errno)
			}
		}
		close(stop)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

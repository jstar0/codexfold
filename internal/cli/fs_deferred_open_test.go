package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/vfs"
)

func TestOpenManagedSessionDeferredReadsExactStateAndRejectsWriter(t *testing.T) {
	store, state, want := deferredManagedSessionFixture(t)
	directory := filepath.Join(store, "fs", "sessions", state.SessionID)
	leasePath := filepath.Join(directory, "writer.lease")
	if err := os.WriteFile(leasePath, []byte("stale-owned-loader-lease\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshotDeferredManagedSession(t, directory)

	managed, resolver, err := openManagedSessionDeferred(context.Background(), store, state)
	if err != nil {
		t.Fatalf("openManagedSessionDeferred: %v", err)
	}
	defer resolver.Close()
	handle, err := managed.OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, handle.Size())
	n, readErr := handle.ReadAt(context.Background(), got, 0)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		t.Fatal(readErr)
	}
	if err := handle.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[:n], want) {
		t.Fatalf("deferred managed bytes = %q, want %q", got[:n], want)
	}
	if _, err := managed.OpenWriter(); !errors.Is(err, vfs.ErrSessionRecoveryDeferred) {
		t.Fatalf("OpenWriter error = %v, want ErrSessionRecoveryDeferred", err)
	}
	after := snapshotDeferredManagedSession(t, directory)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("owned loader changed managed session artifacts:\nbefore=%#v\nafter=%#v", before, after)
	}
}

func TestManagedReloadServesPendingSessionWithoutHandingItOver(t *testing.T) {
	store, state, want := deferredManagedSessionFixture(t)
	native := t.TempDir()
	if err := os.Mkdir(filepath.Join(native, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	fs := mountfs.NewCanonical()
	fs.SetNativeRoot(native)
	if err := fs.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	defer fs.CloseSessions()
	fs.SetSessionDeletionPublisher(func(vfs.SessionState, string) error {
		t.Fatal("published a deletion while recovery was pending")
		return nil
	})
	known, routes, packs := make(map[string]uint64), make(map[string]string), make(map[string]string)
	const route = "/sessions/last"
	load := func(open func(context.Context, string, vfs.SessionState) (*vfs.Session, *pack.Resolver, error)) error {
		return upsertCanonicalManagedState(store, fs, state, route, known, routes, packs, mountAcknowledgement{}, func(state vfs.SessionState) (*vfs.Session, *pack.Resolver, error) {
			return open(t.Context(), store, state)
		})
	}
	if err := load(openManagedSessionDeferred); !errors.Is(err, vfs.ErrSessionRecoveryDeferred) {
		t.Fatalf("reload should retry: %v", err)
	}
	if len(known) != 0 || len(routes) != 0 || len(packs) != 0 || writtenMountAcknowledgement(store, state.SessionID).Generation != 0 {
		t.Fatal("acknowledged a session before recovery")
	}
	handle, errno := fs.Open(route, os.O_RDONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	defer fs.Release(handle)
	if _, errno := fs.Open(route, os.O_WRONLY|os.O_TRUNC); errno == 0 {
		t.Fatal("opened for writing during recovery")
	}
	if err := os.WriteFile(filepath.Join(native, "sessions", "other"), []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if fs.Rename("/sessions/other", route) == 0 || fs.Rename(route, "/sessions/moved") == 0 || fs.Unlink(route) == 0 {
		t.Fatal("replaced, moved or removed the pending file")
	}
	got := make([]byte, len(want))
	if n, errno := fs.Read(handle, got, 0); errno != 0 || n != len(want) || !bytes.Equal(got, want) {
		t.Fatalf("pending read: %d, %v", n, errno)
	}
	if err := load(openManagedNamespaceSession); err != nil {
		t.Fatal(err)
	}
	if known[state.SessionID] != state.Generation || routes[state.SessionID] != route || writtenMountAcknowledgement(store, state.SessionID).Generation != state.Generation {
		t.Fatal("the recovered file was not acknowledged")
	}
	writer, errno := fs.Open(route, os.O_WRONLY)
	if errno != 0 {
		t.Fatalf("write after recovery: %v", errno)
	}
	if errno := fs.Release(writer); errno != 0 {
		t.Fatal(errno)
	}
}

func TestOpenManagedSessionDeferredClosesResolverAfterStateFailure(t *testing.T) {
	store, state, _ := deferredManagedSessionFixture(t)
	directory := filepath.Join(store, "fs", "sessions", state.SessionID)
	statePath := filepath.Join(directory, "state.json")
	if err := os.WriteFile(statePath, []byte("broken-state\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshotDeferredManagedSession(t, directory)
	generation, err := pack.CurrentGeneration(store)
	if err != nil {
		t.Fatal(err)
	}
	packLeaseDirectory := filepath.Join(store, "packs", generation, "leases")
	assertNoPackResolverLeases(t, packLeaseDirectory)

	managed, resolver, err := openManagedSessionDeferred(context.Background(), store, state)
	if !errors.Is(err, vfs.ErrSessionRecoveryDeferred) {
		t.Fatalf("openManagedSessionDeferred error = %v, want ErrSessionRecoveryDeferred", err)
	}
	if managed != nil || resolver != nil {
		t.Fatalf("failed deferred open returned resources: managed=%v resolver=%v", managed, resolver)
	}
	after := snapshotDeferredManagedSession(t, directory)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("failed owned loader repaired managed state:\nbefore=%#v\nafter=%#v", before, after)
	}
	assertNoPackResolverLeases(t, packLeaseDirectory)
}

func deferredManagedSessionFixture(t *testing.T) (string, vfs.SessionState, []byte) {
	t.Helper()
	_, store, nativePath := fsFixture(t, true)
	manifest, err := fold.LoadManifest(store, "session")
	if err != nil {
		t.Fatal(err)
	}
	resolver, err := pack.Open(store, pack.OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	managed, openErr := vfs.OpenSession(context.Background(), vfs.SessionOptions{
		Root: store, ManifestPath: fold.ManifestPath(store, manifest.Session.ID), Manifest: manifest, Reader: resolver,
		NativeSnapshot: vfs.NativeFile{Path: nativePath, Bytes: manifest.Source.Bytes, SHA256: manifest.Source.SHA256},
	})
	closeErr := resolver.Close()
	if err := errors.Join(openErr, closeErr); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(nativePath)
	if err != nil {
		t.Fatal(err)
	}
	return store, managed.State(), want
}

type deferredManagedEntry struct {
	Mode fs.FileMode
	Data []byte
	Link string
}

func snapshotDeferredManagedSession(t *testing.T, directory string) map[string]deferredManagedEntry {
	t.Helper()
	snapshot := make(map[string]deferredManagedEntry)
	if err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		if relative == "leases" || strings.HasPrefix(relative, "leases"+string(filepath.Separator)) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		record := deferredManagedEntry{Mode: info.Mode()}
		switch {
		case info.Mode().IsRegular():
			record.Data, err = os.ReadFile(path)
		case info.Mode()&os.ModeSymlink != 0:
			record.Link, err = os.Readlink(path)
		}
		if err != nil {
			return err
		}
		snapshot[relative] = record
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func assertNoPackResolverLeases(t *testing.T, directory string) {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lease-resolver-") {
			t.Fatalf("resolver lease remained after deferred open failure: %s", filepath.Join(directory, entry.Name()))
		}
	}
}

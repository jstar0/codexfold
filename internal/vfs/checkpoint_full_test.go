package vfs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadLastWriteOnFullDisk(t *testing.T) {
	// The disk may have room for the checkpoint and not for the catalog.
	for _, test := range []struct {
		kind, full string
		write      *func(*os.File, []byte) (int, error)
	}{
		{"delta", "checkpoint", &writeCheckpointData}, {"backing", "checkpoint", &writeCheckpointData},
		{"delta", "catalog", &writeCatalogData}, {"backing", "catalog", &writeCatalogData},
	} {
		t.Run(test.kind+" "+test.full, func(t *testing.T) {
			root := t.TempDir()
			manifest, reader, source := sessionFixture(t, root)
			session := openFixtureSession(t, root, manifest, reader, nil)
			writer, err := session.OpenWriter()
			if err != nil {
				t.Fatal(err)
			}
			lock := filepath.Join(root, "locks", sessionDeletionCheckpointLockName(manifest.Session.ID)+".lock")
			if info, err := os.Lstat(lock); err != nil || !info.Mode().IsRegular() {
				t.Fatalf("checkpoint lock missing before the first write: %v", err)
			}
			if test.kind == "backing" {
				if _, err := writer.WriteAt(t.Context(), []byte("!"), 0); err != nil {
					t.Fatal(err)
				}
				source[0] = '!'
				if err := writer.Sync(); err != nil {
					t.Fatal(err)
				}
			}
			// The bytes reached the disk but their checkpoint did not.
			tail := []byte{0, 1, 2, 255}
			if n, err := writer.Append(t.Context(), tail); err != nil || n != len(tail) {
				t.Fatalf("append: %d, %v", n, err)
			}
			write := *test.write
			t.Cleanup(func() { *test.write = write })
			*test.write = func(*os.File, []byte) (int, error) { return 0, syscall.ENOSPC }
			if err := writer.Close(); !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("the writer must report the failed checkpoint: %v", err)
			}
			before, err := loadStateCatalog(session.directory)
			if err != nil {
				t.Fatal(err)
			}
			// A deletion needs the exact history.
			if _, err := loadStateCheckpointChain(session.directory, manifest.Session.ID, true); err != nil {
				t.Fatal(err)
			}
			options := sessionOptions(root, manifest, reader)
			if _, err := OpenSession(t.Context(), options); !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("ordinary recovery without a checkpoint: %v", err)
			}
			options.ReadOnFullDisk = true
			reopened, err := OpenSession(t.Context(), options)
			if err != nil {
				t.Fatal(err)
			}
			defer reopened.Close()
			if err := reopened.DeferredRecovery(); !errors.Is(err, syscall.ENOSPC) || !errors.Is(err, ErrSessionRecoveryDeferred) {
				t.Fatalf("pending checkpoint: %v", err)
			}
			if _, err := reopened.OpenWriter(); !errors.Is(err, ErrSessionRecoveryDeferred) {
				t.Fatalf("write without a checkpoint: %v", err)
			}
			if _, err := reopened.Compact(t.Context(), CompactOptions{}); !errors.Is(err, ErrSessionRecoveryDeferred) {
				t.Fatalf("compact without a checkpoint: %v", err)
			}
			if err := reopened.Recover(t.Context()); !errors.Is(err, ErrSessionRecoveryDeferred) {
				t.Fatalf("recover through a read-only session: %v", err)
			}
			if _, _, err := OpenSessionWithWriter(t.Context(), options); !errors.Is(err, syscall.ENOSPC) {
				t.Fatalf("writer reservation without a checkpoint: %v", err)
			}
			handle, err := reopened.OpenReader()
			if err != nil {
				t.Fatal(err)
			}
			defer handle.Close()
			want := append(bytes.Clone(source), tail...)
			if !bytes.Equal(readHandle(t, handle), want) {
				t.Fatal("the last write is missing on a full disk")
			}
			if current, err := loadStateCatalog(session.directory); err != nil || current != before {
				t.Fatalf("catalog changed: %v", err)
			}
			*test.write = write
			guard, held, err := TryAcquireWriterLeaseGuard(root, manifest.Session.ID)
			if err != nil || !held {
				t.Fatalf("hold the writer lease: %t, %v", held, err)
			}
			busy, err := OpenSession(t.Context(), options)
			if err != nil {
				t.Fatal(err)
			}
			defer busy.Close()
			if ok, err := reopened.Adopt(busy); ok || !errors.Is(err, ErrSessionRecoveryDeferred) {
				t.Fatalf("reload while recovery was skipped: %t, %v", ok, err)
			}
			if err := guard.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := reopened.OpenWriter(); !errors.Is(err, ErrSessionRecoveryDeferred) {
				t.Fatalf("writable after just releasing the lease: %v", err)
			}
			reloaded, err := OpenSession(t.Context(), options)
			if err != nil {
				t.Fatal(err)
			}
			defer reloaded.Close()
			if ok, err := reopened.Adopt(reloaded); err != nil || !ok {
				t.Fatalf("reload after freeing space: %t, %v", ok, err)
			}
			if err := reopened.DeferredRecovery(); err != nil {
				t.Fatal(err)
			}
			if current, err := loadStateCatalog(session.directory); err != nil || current.Sequence <= before.Sequence {
				t.Fatalf("checkpoint was not retried: %v", err)
			}
			writer, err = reopened.OpenWriter()
			if err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(readHandle(t, handle), want) {
				t.Fatal("an existing reader changed during reload")
			}
		})
	}
}

func TestReadOnFullDiskRejectsOtherFailures(t *testing.T) {
	root := t.TempDir()
	manifest, reader, _ := sessionFixture(t, root)
	session := openFixtureSession(t, root, manifest, reader, nil)
	if err := os.WriteFile(session.State().DeltaPath, []byte("last write"), 0o600); err != nil {
		t.Fatal(err)
	}
	options := sessionOptions(root, manifest, reader)
	options.ReadOnFullDisk = true
	write := writeCheckpointData
	t.Cleanup(func() { writeCheckpointData = write })
	writeCheckpointData = func(*os.File, []byte) (int, error) { return 0, syscall.EIO }
	if _, err := OpenSession(t.Context(), options); !errors.Is(err, syscall.EIO) {
		t.Fatalf("I/O error: %v", err)
	}
	writeCheckpointData = func(*os.File, []byte) (int, error) { return 0, syscall.ENOSPC }
	catalog, err := loadStateCatalog(session.directory)
	if err != nil {
		t.Fatal(err)
	}
	pin := filepath.Join(session.directory, "retire.request.json")
	if err := os.WriteFile(pin, []byte(`{"checkpoint_sha256":"`+catalog.CheckpointSHA256+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(t.Context(), options); err == nil || errors.Is(err, ErrSessionRecoveryDeferred) {
		t.Fatalf("read through a retirement pin: %v", err)
	}
	if err := os.Remove(pin); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(session.directory, "backing-unknown.jsonl"), []byte("unaccounted"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenSession(t.Context(), options); err == nil {
		t.Fatal("unexplained bytes allowed a read-only recovery")
	}
}

// Once the original is given up, the folded file is the only one. Nothing that
// reading it needs may have to be created from then on, as the disk may be full.
func TestReadAfterTheOriginalIsGoneNeedsNoRoom(t *testing.T) {
	root := t.TempDir()
	manifest, reader, source := sessionFixture(t, root)
	hiddenSnapshot := filepath.Join(root, "fs", "snapshots", "session", "native.jsonl")
	if err := os.MkdirAll(filepath.Dir(hiddenSnapshot), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(manifest.Session.RolloutPath, hiddenSnapshot); err != nil {
		t.Fatal(err)
	}
	native := NativeFile{Path: hiddenSnapshot, Bytes: manifest.Source.Bytes, SHA256: manifest.Source.SHA256}
	options := sessionOptions(root, manifest, reader)
	options.NativeSnapshot = native
	serving, err := OpenSession(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer serving.Close()
	maintenance, err := OpenSession(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer maintenance.Close()
	visible, err := maintenance.MaterializeCurrent(t.Context(), filepath.Join(root, "proof.jsonl"), false)
	if err != nil {
		t.Fatal(err)
	}
	writer, err := maintenance.OpenWriter()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := maintenance.RetireNativeSnapshot(native, visible); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	// From here on no reader can put a file in place.
	leases := filepath.Join(serving.directory, "leases")
	directories := []string{leases}
	entries, err := os.ReadDir(leases)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		directories = append(directories, filepath.Join(leases, entry.Name()))
	}
	for _, directory := range directories {
		if err := os.Chmod(directory, 0o500); err != nil {
			t.Fatal(err)
		}
		defer os.Chmod(directory, 0o700)
	}
	read := func(session *Session, who string) {
		t.Helper()
		handle, err := session.OpenReader()
		if err != nil {
			t.Fatalf("%s: %v", who, err)
		}
		defer handle.Close()
		if !bytes.Equal(readHandle(t, handle), source) {
			t.Fatalf("%s: wrong bytes", who)
		}
		if active, err := sessionDeletionReadersActive(leases); err != nil || !active {
			t.Fatalf("%s: a reader that nobody sees: %t, %v", who, active, err)
		}
	}
	// A program that wants to write makes the service notice the new generation.
	writer, err = serving.OpenWriter()
	if err != nil {
		t.Fatal(err)
	}
	if serving.State().Generation != 2 {
		t.Fatalf("generation %d", serving.State().Generation)
	}
	read(serving, "the service")
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	options.NativeSnapshot = NativeFile{}
	options.ReadOnFullDisk = true
	later, err := OpenSession(t.Context(), options)
	if err != nil {
		t.Fatal(err)
	}
	defer later.Close()
	read(later, "a new service")
}

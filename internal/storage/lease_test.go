package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestLeaseReportsActiveUntilClosed(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "leases")
	lease, err := AcquireLease(directory, "generation")
	if err != nil {
		t.Fatalf("AcquireLease: %v", err)
	}
	active, err := DirectoryHasActiveLease(directory, true)
	if err != nil {
		t.Fatalf("DirectoryHasActiveLease: %v", err)
	}
	if !active {
		t.Fatal("held lease was not reported active")
	}
	if err := lease.Close(); err != nil {
		t.Fatalf("close lease: %v", err)
	}
	active, err = DirectoryHasActiveLease(directory, true)
	if err != nil {
		t.Fatalf("DirectoryHasActiveLease after close: %v", err)
	}
	if active {
		t.Fatal("closed lease remained active")
	}
}

func TestAcquireLeaseDoesNotCreateMissingAncestorDirectories(t *testing.T) {
	root := t.TempDir()
	missingParent := filepath.Join(root, "missing-generation")
	if _, err := AcquireLease(filepath.Join(missingParent, "leases"), "reader"); err == nil {
		t.Fatal("lease unexpectedly created a missing generation tree")
	}
	if _, err := os.Lstat(missingParent); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing generation was recreated: %v", err)
	}
}

func TestDirectoryHasActiveLeaseCleansUnlockedStaleFiles(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "leases")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(directory, ".lease-stale")
	if err := os.WriteFile(stale, []byte("stale\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	active, err := DirectoryHasActiveLease(directory, true)
	if err != nil {
		t.Fatalf("DirectoryHasActiveLease: %v", err)
	}
	if active {
		t.Fatal("unlocked stale lease was reported active")
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("stale lease remains: %v", err)
	}
}

func TestReadersShareALeaseThatStays(t *testing.T) {
	generation := t.TempDir()
	directory := filepath.Join(generation, "leases")
	active := func(want bool) {
		t.Helper()
		if got, err := DirectoryHasActiveLease(directory, false); err != nil || got != want {
			t.Fatalf("active %v %v, want %v", got, err, want)
		}
	}
	first, err := AcquireReadLease(directory)
	if err != nil {
		t.Fatal(err)
	}
	second, err := AcquireReadLease(directory)
	if err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	active(true)
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
	active(false)
	// Nothing new can be created from here on, as on a full disk.
	if err := os.Chmod(directory, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(directory, 0o700)
	third, err := AcquireReadLease(directory)
	if err != nil {
		t.Fatalf("reading needs room on the disk: %v", err)
	}
	active(true)
	if err := third.Close(); err != nil {
		t.Fatal(err)
	}
	active(false)
}

func TestReadLeaseWaitsForACheckAndMissesNoRemoval(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "leases")
	done := make(chan error, 1)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			if active, err := DirectoryHasActiveLease(directory, false); err != nil {
				done <- err
				return
			} else if !active {
				_ = os.Remove(filepath.Join(directory, readLeaseName))
			}
		}
	}()
	for range 300 {
		lease, err := AcquireReadLease(directory)
		if err != nil {
			t.Fatal(err)
		}
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

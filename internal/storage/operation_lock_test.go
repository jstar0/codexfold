package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestOperationLockExcludesSecondMutation(t *testing.T) {
	store := t.TempDir()
	first, err := AcquireOperationLock(store, "objects")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireOperationLock(store, "objects"); err == nil || !strings.Contains(err.Error(), "already held") {
		t.Fatalf("second lock error = %v, want held rejection", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireOperationLock(store, "objects")
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestObjectLockWaitsOnlyForShortConflicts(t *testing.T) {
	store := t.TempDir()
	first, err := AcquireOperationLock(store, "objects")
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	synctest.Test(t, func(t *testing.T) {
		started := time.Now()
		if _, err := AcquireObjectLock(t.Context(), store); !errors.Is(err, ErrOperationLockHeld) {
			t.Fatalf("long conflict: %v", err)
		}
		if elapsed := time.Since(started); elapsed != 250*time.Millisecond {
			t.Fatalf("waited %v", elapsed)
		}
		maintenance, err := BeginMaintenance(t.Context(), store)
		if err != nil {
			t.Fatal(err)
		}
		defer maintenance.Close()
		if requested, err := RequestForegroundAccess(store); err != nil || !requested {
			t.Fatalf("request foreground: %t, %v", requested, err)
		}
		if _, err := AcquireObjectLock(maintenance.Context(), store); !errors.Is(err, context.Canceled) || !errors.Is(maintenance.YieldError(err), ErrManagedSessionBusy) {
			t.Fatalf("yielded while waiting: %v", err)
		}
		released := make(chan error, 1)
		time.AfterFunc(30*time.Millisecond, func() { released <- first.Close() })
		second, err := AcquireObjectLock(t.Context(), store)
		if closeErr := <-released; closeErr != nil || err != nil {
			t.Fatalf("short conflict: close=%v, acquire=%v", closeErr, err)
		}
		defer second.Close()
		if _, err := AcquireOperationLock(store, "objects"); !errors.Is(err, ErrOperationLockHeld) {
			t.Fatalf("another owner entered: %v", err)
		}
	})
}

func TestOperationLockWithinTimesOutAndRecovers(t *testing.T) {
	store := t.TempDir()
	first, err := AcquireOperationLock(store, "checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if _, err := AcquireOperationLockWithin(store, "checkpoint", 25*time.Millisecond); !errors.Is(err, ErrOperationLockHeld) {
		t.Fatalf("timed lock error = %v, want held", err)
	}
	if elapsed := time.Since(started); elapsed < 20*time.Millisecond || elapsed > time.Second {
		t.Fatalf("timed lock waited %s", elapsed)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := AcquireOperationLockWithin(store, "checkpoint", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestOperationLockCreatesMissingStoreRoot(t *testing.T) {
	store := filepath.Join(t.TempDir(), "new-store")
	lock, err := AcquireOperationLock(store, "objects")
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(store)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("operation lock store root info=%v err=%v", info, err)
	}
}

func TestOperationLockRejectsSymlinkedLockDirectory(t *testing.T) {
	store := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(store, "locks")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := AcquireOperationLock(store, "session-deletions"); err == nil {
		t.Fatal("operation lock accepted a symlinked lock directory")
	}
	entries, err := os.ReadDir(outside)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("operation lock wrote outside the store: %#v", entries)
	}
}

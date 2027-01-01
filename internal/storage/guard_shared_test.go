package storage

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sharedTestGuard(t *testing.T) (SharedInventoryGuard, string) {
	t.Helper()
	store := t.TempDir()
	guard := Guard{StoreDir: store, Limits: DefaultLimits, Probe: func(string) (int64, error) { return 1 << 40, nil }}
	return SharedInventoryGuard{Guard: guard, MaxAge: time.Hour}, store
}

func stubScan(t *testing.T, fn func(context.Context, Options) (Inventory, error)) {
	t.Helper()
	previous := scanInventory
	scanInventory = fn
	t.Cleanup(func() { scanInventory = previous })
}

func TestSharedInventoryGuardScansOnceWithinMaxAge(t *testing.T) {
	guard, store := sharedTestGuard(t)
	var scans atomic.Int32
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		scans.Add(1)
		return Inventory{StoreDir: options.StoreDir}, nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := guard.Check(context.Background(), Projection{Operation: "copy-on-write"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if got := scans.Load(); got != 1 {
		t.Fatalf("scans = %d, want 1 for %s", got, store)
	}
}

func TestSharedInventoryGuardStaleInventoryDoesNotBlockForeground(t *testing.T) {
	guard, _ := sharedTestGuard(t)
	guard.MaxAge = time.Nanosecond
	release := make(chan struct{})
	var scans atomic.Int32
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		if scans.Add(1) > 1 {
			<-release
		}
		return Inventory{StoreDir: options.StoreDir}, nil
	})
	if _, err := guard.Check(context.Background(), Projection{Operation: "copy-on-write"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	done := make(chan error, 1)
	go func() {
		_, err := guard.Check(context.Background(), Projection{Operation: "copy-on-write"})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("check blocked behind a background refresh of a stale inventory")
	}
	close(release)
}

func TestSharedInventoryGuardFirstScanErrorPropagatesAndRetries(t *testing.T) {
	guard, _ := sharedTestGuard(t)
	boom := errors.New("scan failed")
	var scans atomic.Int32
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		if scans.Add(1) == 1 {
			return Inventory{}, boom
		}
		return Inventory{StoreDir: options.StoreDir}, nil
	})
	if _, err := guard.Check(context.Background(), Projection{Operation: "copy-on-write"}); !errors.Is(err, boom) {
		t.Fatalf("first check error = %v, want %v", err, boom)
	}
	if _, err := guard.Check(context.Background(), Projection{Operation: "copy-on-write"}); err != nil {
		t.Fatalf("second check error = %v", err)
	}
}

func TestSharedInventoryGuardStillEnforcesFreeSpace(t *testing.T) {
	guard, _ := sharedTestGuard(t)
	guard.Guard.Probe = func(string) (int64, error) { return 1, nil }
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		return Inventory{StoreDir: options.StoreDir}, nil
	})
	_, err := guard.Check(context.Background(), Projection{Operation: "copy-on-write", AdditionalPersistentBytes: 1 << 20, TemporaryBytes: 1 << 20, TemporaryPersistentOverlapBytes: 1 << 20})
	if !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("error = %v, want ErrBudgetExceeded", err)
	}
}

func TestSharedInventoryGuardCancelledWaiterReturns(t *testing.T) {
	guard, _ := sharedTestGuard(t)
	release := make(chan struct{})
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		<-release
		return Inventory{StoreDir: options.StoreDir}, nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := guard.Check(ctx, Projection{Operation: "copy-on-write"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want deadline exceeded", err)
	}
	close(release)
}

func TestKnownBytesCountsWhatWasAddedSinceTheInventory(t *testing.T) {
	guard, store := sharedTestGuard(t)
	var scans atomic.Int32
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		return Inventory{StoreDir: options.StoreDir, TotalPhysicalBytes: 1000 * int64(scans.Add(1))}, nil
	})
	known := func(want int64) {
		t.Helper()
		if bytes, err := guard.KnownBytes(context.Background()); err != nil || bytes != want {
			t.Fatalf("known bytes = %d, %v, want %d", bytes, err, want)
		}
	}
	known(1000)
	NoteAdded(store, 30)
	NoteAdded(store, 7)
	known(1037)
	if scans.Load() != 1 {
		t.Fatalf("scans = %d, want 1", scans.Load())
	}
	// The next inventory holds what was added, so nothing counts twice for long.
	guard.MaxAge = time.Nanosecond
	time.Sleep(time.Millisecond)
	known(1037)
	guard.MaxAge = time.Hour
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if bytes, err := guard.KnownBytes(context.Background()); err == nil && bytes == 2000 {
			break
		} else if time.Now().After(deadline) {
			t.Fatalf("known bytes stayed at %d, %v", bytes, err)
		}
	}
}

// An inventory that was being taken while something was written may lack it.
func TestKnownBytesCountsWhatWasAddedDuringTheInventory(t *testing.T) {
	guard, store := sharedTestGuard(t)
	started, finish := make(chan struct{}, 2), make(chan struct{})
	stubScan(t, func(_ context.Context, options Options) (Inventory, error) {
		started <- struct{}{}
		<-finish
		return Inventory{StoreDir: options.StoreDir, TotalPhysicalBytes: 1000}, nil
	})
	for range 2 {
		cache := sharedInventoryFor(store)
		cache.mu.Lock()
		cache.startRefreshLocked(store)
		flight := cache.flight
		cache.mu.Unlock()
		<-started
		NoteAdded(store, 30)
		finish <- struct{}{}
		<-flight
		if bytes, err := guard.KnownBytes(t.Context()); err != nil || bytes != 1030 {
			t.Fatalf("known bytes = %d, %v, want 1030", bytes, err)
		}
	}
}

func TestKnownBytesGuardKeepsEveryLimit(t *testing.T) {
	store := t.TempDir()
	available := int64(1 << 40)
	guard := Guard{StoreDir: store, Limits: Limits{MaxPhysicalBytes: 100, MaxTemporaryBytes: 50, FreeSpaceReserveBytes: 10}, Probe: func(string) (int64, error) { return available, nil }}
	check := func(physical, added int64) error {
		_, err := KnownBytesGuard{Guard: guard, PhysicalBytes: physical}.Check(context.Background(), Projection{Operation: "fold", AdditionalPersistentBytes: added})
		return err
	}
	if err := check(60, 40); err != nil {
		t.Fatal(err)
	}
	if err := check(61, 40); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("a store over its limit was accepted: %v", err)
	}
	available = 49
	if err := check(0, 40); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("a full disk was accepted: %v", err)
	}
}

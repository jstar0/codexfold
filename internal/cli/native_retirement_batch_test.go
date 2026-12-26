package cli

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/vfs"
)

func TestNativeRetirementBatchReusesProofAndRetainsMutationLock(t *testing.T) {
	fixture := interruptedCanonicalMigrationFixture(t)
	defer fixture.resolver.Close()
	batch := &nativeRetirementBatch{}
	defer batch.Close()
	for range 3 {
		_, resolver, err := batch.open(context.Background(), fixture.store, fixture.managed.State())
		if err != nil {
			t.Fatal(err)
		}
		resolver.Close()
	}
	if batch.verifications != 1 {
		t.Fatalf("full verifications=%d want=1", batch.verifications)
	}
	if _, err := pack.Build(context.Background(), fixture.store, pack.BuildOptions{}); err == nil {
		t.Fatal("pack mutation allowed during shared proof")
	}
	state := fixture.managed.State()
	data, err := os.ReadFile(state.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(state.ManifestPath, append(data, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, r, err := batch.open(context.Background(), fixture.store, state); err == nil {
		r.Close()
		t.Fatal("changed manifest reused proof")
	}
	batch.Close()
	if _, r, err := batch.open(context.Background(), fixture.store, state); err == nil {
		r.Close()
		t.Fatal("closed batch remained valid")
	}
}

func TestNativeRetirementBatchInspectsOnlyItsTargetState(t *testing.T) {
	fixture := interruptedCanonicalMigrationFixture(t)
	defer fixture.resolver.Close()
	other := filepath.Join(fixture.store, "fs", "sessions", "other")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "state.json"), []byte("in-flight publication"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.WithValue(context.Background(), nativeRetirementBatchKey{}, &nativeRetirementBatch{})
	state, err := nativeRetirementState(ctx, fixture.store, "session")
	if err != nil || state.SessionID != "session" {
		t.Fatalf("unrelated publication blocked target: %v", err)
	}
	if _, err := nativeRetirementState(ctx, fixture.store, "other"); err == nil {
		t.Fatal("invalid target state was accepted")
	}
}

func TestNativeRetirementRunsAsManyAsAskedFor(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx = context.WithValue(ctx, nativeRetirementWorkersKey{}, 4)
	var active, peak atomic.Int32
	var once sync.Once
	ready := make(chan struct{})
	completed := 0
	states := make([]vfs.SessionState, 12)
	runNativeRetirementGroup(ctx, states, func(vfs.SessionState) error {
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		if n == 4 {
			once.Do(func() { close(ready) })
		}
		select {
		case <-ready:
		case <-ctx.Done():
			return ctx.Err()
		}
		time.Sleep(time.Millisecond)
		return nil
	}, func(_ vfs.SessionState, err error) {
		if err != nil {
			t.Error(err)
		}
		completed++
	})
	if peak.Load() != 4 || completed != len(states) || active.Load() != 0 {
		t.Fatalf("peak=%d completed=%d active=%d", peak.Load(), completed, active.Load())
	}
}

// The service cleans up while people work. One file at a time, and half of the
// time nothing at all.
func TestNativeRetirementOfTheServiceRestsBetweenFiles(t *testing.T) {
	const files, work = 6, 30 * time.Millisecond
	var active, peak int32
	var worked time.Duration
	started := time.Now()
	runNativeRetirementGroup(withBackgroundWork(context.Background()), make([]vfs.SessionState, files), func(vfs.SessionState) error {
		peak = max(peak, atomic.AddInt32(&active, 1))
		defer atomic.AddInt32(&active, -1)
		began := time.Now()
		time.Sleep(work)
		worked += time.Since(began)
		return nil
	}, func(vfs.SessionState, error) {})
	if took := time.Since(started); peak != 1 || took < worked*19/10 {
		t.Fatalf("%d at once, %v of work in %v", peak, worked, took)
	}
}

func TestStatesChangedTellsACleanUpFromEverythingElse(t *testing.T) {
	original := vfs.NativeFile{Path: "native.jsonl", Bytes: 1, SHA256: "a"}
	before := []vfs.SessionState{{SessionID: "a", Generation: 1, NativeSnapshot: original}, {SessionID: "b", Generation: 4}}
	for name, test := range map[string]struct {
		after                []vfs.SessionState
		changed, onlyRetired bool
	}{
		"the same":            {[]vfs.SessionState{before[0], before[1]}, false, false},
		"cleaned up":          {[]vfs.SessionState{{SessionID: "a", Generation: 2}, before[1]}, true, true},
		"written to as well":  {[]vfs.SessionState{{SessionID: "a", Generation: 3}, before[1]}, true, false},
		"another one changed": {[]vfs.SessionState{{SessionID: "a", Generation: 2}, {SessionID: "b", Generation: 5}}, true, false},
		"one is gone":         {before[:1], true, false},
	} {
		if changed, onlyRetired := statesChanged(before, test.after); changed != test.changed || onlyRetired != test.onlyRetired {
			t.Errorf("%s: changed %t, only cleaned up %t", name, changed, onlyRetired)
		}
	}
}

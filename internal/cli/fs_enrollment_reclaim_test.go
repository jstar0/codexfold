package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

func TestEnrollmentRemainingWaitingExcludesCompletedSessions(t *testing.T) {
	result := FSEnrollmentApplyResult{
		Plan: enroll.Plan{Decisions: []enroll.Decision{
			{Selected: true},
			{Reasons: []enroll.Reason{enroll.ReasonBatchLimit}},
		}},
	}
	for applied, want := range map[int]int{0: 2, 1: 1, 2: 0, 3: 0} {
		result.Apply.Applied = applied
		if got := enrollmentRemainingWaiting(result); got != want {
			t.Fatalf("applied=%d waiting=%d want=%d", applied, got, want)
		}
	}
}

func TestEnrollmentFailureKindExplainsBudgetAndStorageBlockers(t *testing.T) {
	for _, test := range []struct {
		err  error
		want string
	}{
		{errors.New("pack build rejected by [temporary-budget]"), "budget"},
		{errors.New("pack doctor reported 95 issue(s)"), "storage"},
		{errors.New("fold doctor reported 1 issue: bad manifest"), "storage"},
		{errors.New("transient command failure"), "operation"},
		{nil, ""},
	} {
		if got := enrollmentFailureKind(test.err); got != test.want {
			t.Fatalf("error=%v kind=%q want=%q", test.err, got, test.want)
		}
	}
}

// A replacement can finish folding between the build and either check, or
// even after the catch-up build. No concurrent writer is needed to put it there.
func TestEnrollmentChecksAReplacementFoldedAfterPacking(t *testing.T) {
	for _, when := range []string{"before pack check", "before store check", "before loose retirement", "missing object"} {
		t.Run(when, func(t *testing.T) {
			home, store, native, _ := nativeEnrollmentFixture(t, true)
			allowEnrollmentWriterProbe(t)
			allowEnrollmentNamespaceReadiness(t)
			markCandidatesStable(t, home, native, store)
			fakeEnrollmentDaemon(t, nil)
			probe, run, gc := mountHealthProbe, runEnrollmentCommand, runEnrollmentStorageGC
			t.Cleanup(func() { mountHealthProbe, runEnrollmentCommand, runEnrollmentStorageGC = probe, run, gc })
			mountHealthProbe = func(string) error { return nil }
			collected := false
			runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
				collected = true
				return storage.StorageGCResult{}, nil
			}
			inserted, builds := false, 0
			runEnrollmentCommand = func(ctx context.Context, args []string) error {
				root := NewRootCommand()
				root.SetOut(io.Discard)
				root.SetErr(io.Discard)
				root.SetArgs(args)
				if err := root.ExecuteContext(ctx); err != nil {
					return err
				}
				if args[1] == "build" {
					builds++
					if builds == 2 && when == "before loose retirement" {
						foldFixtureManifest(t, store, "later", "", []byte("{\"later\":true}\n"))
					}
				}
				if inserted || builds == 0 || (when == "before store check" && args[1] != "doctor") {
					return nil
				}
				inserted = true
				foldFixtureManifest(t, store, "late", "", []byte("{\"late\":true}\n"))
				past := time.Now().Add(-time.Hour)
				if err := os.Chtimes(fold.ManifestPath(store, "late"), past, past); err != nil {
					t.Fatal(err)
				}
				if when == "missing object" {
					m, err := fold.LoadManifest(store, "late")
					if err != nil {
						t.Fatal(err)
					}
					if err := os.Remove(fold.NewObjectStore(store).ObjectPath(m.Parts[0].Object.SHA256)); err != nil {
						t.Fatal(err)
					}
				}
				return nil
			}
			result, err := runEnrollmentCycle(withBackgroundWork(t.Context()), nativeEnrollmentFlags(home, store, native, 1))
			if !inserted {
				t.Fatalf("did not reach the build: %v", err)
			}
			if when == "missing object" {
				if enrollmentFailureKind(err) != "storage" || !strings.Contains(err.Error(), "late.json") || !strings.Contains(err.Error(), "open object") || collected {
					t.Fatalf("missing object: %v, collected=%t", err, collected)
				}
				return
			}
			if err != nil || !collected || !result.Maintenance.PackRecovered || !result.Maintenance.LooseRetirementRan {
				t.Fatalf("loose retirement=%t, collected=%t: %v", result.Maintenance.LooseRetirementRan, collected, err)
			}
			want := 2
			if when == "before loose retirement" {
				want = 3
			}
			report, err := pack.Doctor(t.Context(), store)
			if err != nil || builds != want || report.IssueCount != 0 || report.VerifiedManifestCount != want {
				t.Fatalf("pack after %d builds: %+v, %v", builds, report, err)
			}
		})
	}
}

func TestPeriodicEnrollmentDeferredReclaimStaysIncompleteWithoutError(t *testing.T) {
	oldRunner := runServiceEnrollmentCycle
	t.Cleanup(func() { runServiceEnrollmentCycle = oldRunner })
	store := t.TempDir()
	runServiceEnrollmentCycle = func(_ context.Context, _ enrollmentFlags, hooks enrollmentApplyHooks) (FSEnrollmentApplyResult, error) {
		hooks.reportProgress(5, 6)
		return FSEnrollmentApplyResult{Maintenance: FSEnrollmentMaintenanceResult{ReclaimDeferred: true}}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runPeriodicEnrollment(ctx, enrollmentFlags{storeDir: store}, time.Minute, nil)
	}()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(3 * enrollmentPolicyPollInterval)
	for time.Now().Before(deadline) {
		progress, err := enroll.LoadProgress(enroll.ProgressPath(store))
		if err == nil && progress.Phase == enroll.PhaseWaitingReclaim {
			if progress.CycleDone != 5 || progress.CycleTotal != 6 || progress.LastError != "" || progress.ErrorKind != "" {
				t.Fatalf("deferred cleanup reported failure/completion: %+v", progress)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	progress, err := enroll.LoadProgress(enroll.ProgressPath(store))
	t.Fatalf("deferred cleanup was not published: progress=%#v error=%v", progress, err)
}

// Once every original in the batch is gone, only a busy cleanup step
// separates the waiting files from the next round.
func TestFullBatchRetriesBusyCleanupBeforeFoldingMore(t *testing.T) {
	g := newGatedMaintenance(t)
	previous, pause := runServiceEnrollmentCycle, enrollmentBacklogMinPause
	t.Cleanup(func() { runServiceEnrollmentCycle, enrollmentBacklogMinPause = previous, pause })
	enrollmentBacklogMinPause = time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var steps []string
	runServiceEnrollmentCycle = func(context.Context, enrollmentFlags, enrollmentApplyHooks) (FSEnrollmentApplyResult, error) {
		steps = append(steps, "fold")
		if len(steps) > 1 {
			cancel()
			return FSEnrollmentApplyResult{}, nil
		}
		return FSEnrollmentApplyResult{
			Plan:        enroll.Plan{Decisions: []enroll.Decision{{Selected: true}, {Reasons: []enroll.Reason{enroll.ReasonBatchLimit}}}},
			Apply:       enroll.ApplyResult{Applied: 1},
			Maintenance: FSEnrollmentMaintenanceResult{NativeRetired: 1, ReclaimDeferred: true},
		}, nil
	}
	runEnrollmentStorageGC = func(ctx context.Context, _ string) (storage.StorageGCResult, error) {
		if !isBackgroundWork(ctx) {
			t.Error("cleanup ran as foreground work")
		}
		steps = append(steps, "clean")
		return storage.StorageGCResult{}, nil
	}
	runPeriodicEnrollment(ctx, enrollmentFlags{codexHome: g.home, storeDir: g.store}, 5*time.Minute, func(_ FSEnrollmentApplyResult, err error) {
		if err != nil {
			t.Errorf("unexpected cleanup failure: %v", err)
			cancel()
		}
	})
	if !reflect.DeepEqual(steps, []string{"fold", "clean", "fold"}) {
		t.Fatalf("got %v, want one cleanup retry before the next round", steps)
	}
}

func TestFullBatchRetryRespectsPolicy(t *testing.T) {
	previous := runServiceEnrollmentCycle
	t.Cleanup(func() { runServiceEnrollmentCycle = previous })
	for _, test := range []string{"manual batch", "changed batch", "disabled", "failed round", "nothing waiting"} {
		t.Run(test, func(t *testing.T) {
			home := t.TempDir()
			flags := enrollmentFlags{codexHome: home, storeDir: filepath.Join(home, "fold-store")}
			if test == "manual batch" {
				flags.batchSize = 1
			}
			runServiceEnrollmentCycle = func(context.Context, enrollmentFlags, enrollmentApplyHooks) (FSEnrollmentApplyResult, error) {
				result := FSEnrollmentApplyResult{
					Apply:       enroll.ApplyResult{Applied: 1},
					Maintenance: FSEnrollmentMaintenanceResult{NativeRetired: 1, ReclaimDeferred: true},
				}
				if test != "nothing waiting" {
					result.Plan.Decisions = []enroll.Decision{{Reasons: []enroll.Reason{enroll.ReasonBatchLimit}}}
				}
				if test == "failed round" {
					return result, errors.New("verification failed")
				}
				return result, nil
			}
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				if test == "changed batch" || test == "disabled" {
					time.AfterFunc(time.Second, func() {
						control := enroll.Control{Enabled: test != "disabled", Interval: 5 * time.Minute, StableFor: time.Hour, BatchSize: 2}
						if err := enroll.SaveControl(enroll.ControlPath(flags.storeDir), control); err != nil {
							t.Error(err)
						}
					})
				}
				rounds := 0
				runPeriodicEnrollment(ctx, flags, 5*time.Minute, func(FSEnrollmentApplyResult, error) { rounds++ })
				if rounds != 1 {
					t.Errorf("got %d rounds including cleanup, want one", rounds)
				}
			})
		})
	}
}

func TestFullBatchReclaimDelay(t *testing.T) {
	const step = 8 * time.Second
	const interval = 5 * time.Minute
	for _, test := range []struct {
		name              string
		retrying, busy    bool
		retired, deferred int
		want              time.Duration
		cleanupOnly       bool
	}{
		{"all done", false, false, 20, 0, step, false},
		{"busy after the last original", false, true, 20, 0, step, true},
		{"another original still busy", false, true, 20, 1, interval, false},
		{"retirement incomplete", false, true, 19, 0, interval, false},
		{"busy twice", true, true, 0, 0, interval, false},
		{"second try finished", true, false, 0, 0, step, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := FSEnrollmentApplyResult{
				Maintenance: FSEnrollmentMaintenanceResult{ReclaimDeferred: test.busy, NativeRetired: test.retired, NativeDeferred: test.deferred},
			}
			if !test.retrying {
				result.Apply.Applied = 20
				result.Plan.Decisions = []enroll.Decision{{Reasons: []enroll.Reason{enroll.ReasonBatchLimit}}}
			}
			got, only := enrollmentBacklogPause(result, test.retrying, step, interval)
			if got != test.want || only != test.cleanupOnly {
				t.Fatalf("wait %s cleanup=%t, want %s cleanup=%t", got, only, test.want, test.cleanupOnly)
			}
			if got, only := enrollmentBacklogPause(result, test.retrying, step, time.Second); got != time.Second || only {
				t.Fatalf("shorter interval changed: wait %s cleanup=%t", got, only)
			}
		})
	}
}

func TestEnrollmentReclaimProgressWaitsForMaintenance(t *testing.T) {
	for _, failure := range []string{"", "retire-native", "retire-loose", "gc", "busy"} {
		name := failure
		if name == "" {
			name = "success"
		}
		t.Run(name, func(t *testing.T) {
			home, store, nativeRoot, rollout := nativeEnrollmentFixture(t, true)
			allowEnrollmentWriterProbe(t)
			allowEnrollmentNamespaceReadiness(t)
			markCandidatesStable(t, home, nativeRoot, store)
			fakeEnrollmentDaemon(t, nil)
			oldProbe, oldRunner := mountHealthProbe, runEnrollmentCommand
			oldDiscover, oldGC := discoverEnrollmentSessionStates, runEnrollmentStorageGC
			t.Cleanup(func() {
				mountHealthProbe, runEnrollmentCommand = oldProbe, oldRunner
				discoverEnrollmentSessionStates, runEnrollmentStorageGC = oldDiscover, oldGC
			})
			mountHealthProbe = func(string) error { return nil }
			discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) {
				return []vfs.SessionState{{SessionID: "session", NativeSnapshot: vfs.NativeFile{Path: rollout}}}, nil
			}
			var points [][2]int
			var maintenanceCalls []string
			assertIncomplete := func() {
				t.Helper()
				if len(points) == 0 || points[len(points)-1][0] >= points[len(points)-1][1] {
					t.Fatalf("maintenance must not report completion early, progress=%v", points)
				}
			}
			runEnrollmentCommand = func(_ context.Context, args []string) error {
				if len(args) > 1 && (args[1] == "retire-native" || args[1] == "retire-loose") {
					assertIncomplete()
					maintenanceCalls = append(maintenanceCalls, args[1])
					if failure == "busy" && args[1] == "retire-loose" {
						return storage.ErrManagedSessionBusy
					}
					if args[1] == failure {
						return errors.New("injected maintenance failure")
					}
				}
				return nil
			}
			runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
				assertIncomplete()
				maintenanceCalls = append(maintenanceCalls, "gc")
				if failure == "gc" {
					return storage.StorageGCResult{}, errors.New("injected maintenance failure")
				}
				return storage.StorageGCResult{RemovedCount: 1}, nil
			}
			result, err := applyEnrollmentCycle(context.Background(), nativeEnrollmentFlags(home, store, nativeRoot, 1),
				enrollmentApplyHooks{onProgress: func(done, total int) { points = append(points, [2]int{done, total}) }})
			if result.Apply.Applied != 1 {
				t.Fatalf("applied=%d", result.Apply.Applied)
			}
			// One daemon enrollment, pack build, pack verification and the final
			// doctor (4), then native retirement, loose retirement and GC (3).
			wantLast := 7
			if failure == "busy" {
				wantLast = 6
				if err != nil || !result.Maintenance.ReclaimDeferred {
					t.Fatalf("live writer should defer cleanup, result=%+v err=%v", result, err)
				}
			} else if failure != "" {
				wantLast = 6
				if err == nil || !strings.Contains(err.Error(), "injected maintenance failure") {
					t.Fatalf("missing maintenance error: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			var want [][2]int
			for done := 0; done <= 4; done++ {
				want = append(want, [2]int{done, 7})
			}
			for done := 4; done <= wantLast; done++ {
				want = append(want, [2]int{done, 7})
			}
			if !reflect.DeepEqual(points, want) {
				t.Fatalf("progress=%v, want=%v", points, want)
			}
			if !reflect.DeepEqual(maintenanceCalls, []string{"retire-native", "retire-loose", "gc"}) {
				t.Fatalf("maintenance commands=%v", maintenanceCalls)
			}
		})
	}
}

func TestEnrollmentRetriesLooseAfterWriterClosesWithoutNewFold(t *testing.T) {
	oldDiscover, oldRunner, oldGC := discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC
	t.Cleanup(func() {
		discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC = oldDiscover, oldRunner, oldGC
	})
	store := t.TempDir()
	if err := os.MkdirAll(filepath.Join(store, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "objects", "pending.zst"), []byte("test pending object"), 0o600); err != nil {
		t.Fatal(err)
	}
	discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) { return []vfs.SessionState{{SessionID: "retired"}}, nil }
	busy := true
	calls := 0
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if args[1] != "retire-loose" {
			t.Fatalf("unexpected command %v", args)
		}
		calls++
		if busy {
			return storage.ErrManagedSessionBusy
		}
		return nil
	}
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		if busy {
			return storage.StorageGCResult{}, storage.ErrManagedSessionBusy
		}
		return storage.StorageGCResult{}, nil
	}
	first, err := runEnrollmentMaintenance(context.Background(), t.TempDir(), store, 0, true)
	if err != nil || !first.ReclaimDeferred || first.LooseRetirementRan {
		t.Fatalf("first=%+v err=%v", first, err)
	}
	busy = false
	second, err := runEnrollmentMaintenance(context.Background(), t.TempDir(), store, 0, true)
	if err != nil || second.ReclaimDeferred || !second.LooseRetirementRan || calls != 2 {
		t.Fatalf("retry=%+v calls=%d err=%v", second, calls, err)
	}
}

// A session can be cleared away while its original is about to be.
func TestASessionThatIsClearedDuringTheRoundIsNoFailure(t *testing.T) {
	for _, change := range []string{"deleted", "no record", "its folder is there"} {
		t.Run(change, func(t *testing.T) {
			store := t.TempDir()
			folder := filepath.Join(store, "fs", "sessions", "file-a")
			for _, path := range []string{folder, filepath.Join(store, "fs", "deletions"), filepath.Join(store, "manifests")} {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			oldDiscover, oldRunner := discoverEnrollmentSessionStates, runEnrollmentCommand
			t.Cleanup(func() { discoverEnrollmentSessionStates, runEnrollmentCommand = oldDiscover, oldRunner })
			discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) {
				return []vfs.SessionState{{SessionID: "file-a", NativeSnapshot: vfs.NativeFile{Path: "original"}}}, nil
			}
			runEnrollmentCommand = func(ctx context.Context, args []string) error {
				if args[1] != "retire-native" {
					return nil
				}
				if change != "no record" {
					record := []byte(`{"kind":"codexfold-managed-session-deletion","session_id":"file-a"}`)
					if err := os.WriteFile(filepath.Join(store, "fs", "deletions", "file-a.json"), record, 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if change != "its folder is there" {
					if err := os.Remove(folder); err != nil {
						t.Fatal(err)
					}
				}
				return runInProcessNativeRetirement(ctx, args)
			}
			result, err := runEnrollmentMaintenance(t.Context(), t.TempDir(), store, 0, true)
			failed := err != nil && strings.Contains(err.Error(), "retire native snapshot for file-a")
			if failed != (change != "deleted") || result.NativeRetired != 0 {
				t.Fatalf("%+v, %v", result, err)
			}
			if change == "deleted" && (err != nil || result.NativeDeferred != 0) {
				t.Fatalf("%+v, %v", result, err)
			}
		})
	}
}

func TestEnrollmentResumesUnpackedManifestBeforeAnyRetirement(t *testing.T) {
	for _, buildFailure := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "budget-refused"}[buildFailure], func(t *testing.T) {
			store := t.TempDir()
			if err := os.MkdirAll(filepath.Join(store, "packs"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Join(store, "manifests"), 0o700); err != nil {
				t.Fatal(err)
			}
			current := filepath.Join(store, "packs", "CURRENT")
			if err := os.WriteFile(current, []byte("old-generation\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			old := time.Now().Add(-time.Hour)
			if err := os.Chtimes(current, old, old); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(store, "manifests", "pending.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			oldDiscover, oldRunner := discoverEnrollmentSessionStates, runEnrollmentCommand
			t.Cleanup(func() {
				discoverEnrollmentSessionStates, runEnrollmentCommand = oldDiscover, oldRunner
			})
			discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) { return nil, nil }
			var calls []string
			runEnrollmentCommand = func(_ context.Context, args []string) error {
				calls = append(calls, strings.Join(args[:2], " "))
				if buildFailure {
					return errors.New("storage budget exceeded: temporary-budget")
				}
				return nil
			}
			var progress [][2]int
			result, err := runEnrollmentMaintenanceWithProgress(context.Background(), t.TempDir(), store, 0, true, false, func(done, total, _ int) {
				progress = append(progress, [2]int{done, total})
			})
			if buildFailure {
				if err == nil || !strings.Contains(err.Error(), "temporary-budget") || result.PackRecovered || !reflect.DeepEqual(calls, []string{"pack build"}) {
					t.Fatalf("budget refusal must preserve pending data: result=%+v calls=%v err=%v", result, calls, err)
				}
				return
			}
			if err != nil || !result.PackRecovered || !reflect.DeepEqual(calls, []string{"pack build"}) {
				t.Fatalf("pending pack was not resumed before retirement: result=%+v calls=%v err=%v", result, calls, err)
			}
			if len(progress) == 0 || progress[len(progress)-1] != [2]int{3, 3} {
				t.Fatalf("recovery progress=%v", progress)
			}
		})
	}
}

func TestEnrollmentRebuildsWhenPackProofFindsAnOlderUnpackedManifest(t *testing.T) {
	store := t.TempDir()
	if err := os.MkdirAll(filepath.Join(store, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "objects", "pending.zst"), []byte("pending"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldDiscover, oldRunner, oldGC := discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC
	t.Cleanup(func() {
		discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC = oldDiscover, oldRunner, oldGC
	})
	discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) { return []vfs.SessionState{{SessionID: "managed"}}, nil }
	var calls []string
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		calls = append(calls, strings.Join(args[:2], " "))
		if len(calls) == 1 {
			return errors.New("pack doctor reported 95 issue(s)")
		}
		return nil
	}
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) { return storage.StorageGCResult{}, nil }
	result, err := runEnrollmentMaintenance(context.Background(), t.TempDir(), store, 0, true)
	if err != nil || !result.PackRecovered || !result.LooseRetirementRan {
		t.Fatalf("fallback recovery result=%+v err=%v", result, err)
	}
	want := []string{"pack retire-loose", "pack build", "pack retire-loose"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("recovery calls=%v want=%v", calls, want)
	}
}

func TestEnrollmentReclaimCancellationStopsRemainingWork(t *testing.T) {
	for _, cancelAt := range []string{"before", "retire-native", "retire-loose"} {
		t.Run(cancelAt, func(t *testing.T) {
			oldDiscover, oldRunner, oldGC := discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC
			t.Cleanup(func() {
				discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC = oldDiscover, oldRunner, oldGC
			})
			discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) {
				return []vfs.SessionState{
					{SessionID: "first", NativeSnapshot: vfs.NativeFile{Path: "/first"}},
					{SessionID: "second", NativeSnapshot: vfs.NativeFile{Path: "/second"}},
				}, nil
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls []string
			runEnrollmentCommand = func(_ context.Context, args []string) error {
				calls = append(calls, args[1])
				if args[1] == cancelAt {
					cancel()
				}
				return nil
			}
			runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
				t.Fatal("GC ran after cancellation")
				return storage.StorageGCResult{}, nil
			}
			if cancelAt == "before" {
				cancel()
			}
			_, err := runEnrollmentMaintenance(ctx, t.TempDir(), t.TempDir(), 1, true)
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("error=%v, want canceled", err)
			}
			var want []string
			if cancelAt == "retire-native" {
				want = []string{"retire-native"}
			}
			if cancelAt == "retire-loose" {
				want = []string{"retire-native", "retire-native", "retire-loose"}
			}
			if !reflect.DeepEqual(calls, want) {
				t.Fatalf("commands=%v, want=%v", calls, want)
			}
		})
	}
}

func TestEnrollmentReclaimRetriesCollectionWithoutNativeSnapshots(t *testing.T) {
	oldDiscover, oldRunner, oldGC := discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC
	t.Cleanup(func() {
		discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC = oldDiscover, oldRunner, oldGC
	})
	discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) {
		return []vfs.SessionState{{SessionID: "already-retired"}}, nil
	}
	runEnrollmentCommand = func(context.Context, []string) error {
		t.Fatal("no native/loose retirement is needed")
		return nil
	}
	collected := 0
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		collected++
		return storage.StorageGCResult{RemovedCount: 1}, nil
	}
	result, err := runEnrollmentMaintenance(context.Background(), t.TempDir(), t.TempDir(), 0, true)
	if err != nil || collected != 1 || result.StorageGC.RemovedCount != 1 {
		t.Fatalf("deferred old pack was not reconsidered: calls=%d result=%+v err=%v", collected, result, err)
	}
}

func TestEnrollmentLeavesTheStoreAloneWhenTheDaemonEnrolsNothing(t *testing.T) {
	home, store, nativeRoot, rollout := nativeEnrollmentFixture(t, true)
	allowEnrollmentWriterProbe(t)
	allowEnrollmentNamespaceReadiness(t)
	markCandidatesStable(t, home, nativeRoot, store)
	before, err := os.ReadFile(rollout)
	if err != nil {
		t.Fatal(err)
	}
	fakeEnrollmentDaemon(t, func(request enrollmentRequest) enrollmentResult {
		return enrollmentResult{ID: request.ID, Route: request.Route, Error: "retained canonical snapshot already exists"}
	})
	oldProbe, oldRunner := mountHealthProbe, runEnrollmentCommand
	oldDiscover, oldGC := discoverEnrollmentSessionStates, runEnrollmentStorageGC
	t.Cleanup(func() {
		mountHealthProbe, runEnrollmentCommand = oldProbe, oldRunner
		discoverEnrollmentSessionStates, runEnrollmentStorageGC = oldDiscover, oldGC
	})
	mountHealthProbe = func(string) error { return nil }
	discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) {
		t.Fatal("nothing was enrolled; there is nothing new to reclaim")
		return nil, nil
	}
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		t.Fatalf("nothing was enrolled; command %v must not run", args)
		return nil
	}
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		t.Fatal("nothing was enrolled; GC must not run")
		return storage.StorageGCResult{}, nil
	}

	result, err := applyEnrollmentCycle(context.Background(), nativeEnrollmentFlags(home, store, nativeRoot, 1), enrollmentApplyHooks{})
	if err == nil || !strings.Contains(err.Error(), "retained canonical snapshot already exists") {
		t.Fatalf("a file the daemon could not enrol must still be reported: %v", err)
	}
	if result.Apply.Applied != 0 {
		t.Fatalf("applied=%d, want 0", result.Apply.Applied)
	}
	if data, err := os.ReadFile(rollout); err != nil || !bytes.Equal(data, before) {
		t.Fatalf("native file changed: bytes=%d err=%v", len(data), err)
	}
}

func TestEnrollmentFoldsTheRestWhenOneSessionCannotBeFolded(t *testing.T) {
	home, store, nativeRoot, _ := nativeEnrollmentFixture(t, true)
	addNativeEnrollmentCandidate(t, nativeRoot, "second", nil)
	allowEnrollmentWriterProbe(t)
	allowEnrollmentNamespaceReadiness(t)
	markCandidatesStable(t, home, nativeRoot, store)
	oldProbe, oldRunner := mountHealthProbe, runEnrollmentCommand
	oldDiscover, oldGC := discoverEnrollmentSessionStates, runEnrollmentStorageGC
	t.Cleanup(func() {
		mountHealthProbe, runEnrollmentCommand = oldProbe, oldRunner
		discoverEnrollmentSessionStates, runEnrollmentStorageGC = oldDiscover, oldGC
	})
	mountHealthProbe = func(string) error { return nil }
	discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) { return nil, nil }
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		return storage.StorageGCResult{}, nil
	}

	// One rollout is unreadable — torn JSONL, say. Every later cycle would
	// select it again, so aborting here stops folding for good.
	var committed []string
	requests := fakeEnrollmentDaemon(t, func(request enrollmentRequest) enrollmentResult {
		if strings.HasSuffix(request.Route, "rollout-second.jsonl") {
			return enrollmentResult{ID: request.ID, Route: request.Route, Error: "native rollout is not eligible for transparent routing: line 151653 is not valid JSON"}
		}
		committed = append(committed, request.Route)
		return enrollmentResult{ID: request.ID, Route: request.Route, Committed: true}
	})
	packBuilds := 0
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if len(args) > 1 && args[0] == "pack" && args[1] == "build" {
			packBuilds++
		}
		return nil
	}

	result, err := applyEnrollmentCycle(context.Background(), nativeEnrollmentFlags(home, store, nativeRoot, 2), enrollmentApplyHooks{})

	if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("the unfoldable file must still be reported: %v", err)
	}
	if len(*requests) != 2 || !reflect.DeepEqual(committed, []string{"/archived_sessions/rollout-session.jsonl"}) {
		t.Fatalf("committed = %v of %d requests, want the healthy file enrolled anyway", committed, len(*requests))
	}
	if packBuilds != 1 || result.Apply.Applied != 1 {
		t.Fatalf("pack builds = %d, applied = %d, want 1 and 1", packBuilds, result.Apply.Applied)
	}
}

// An older build could reuse a deleted id for a later file, leaving a state
// pinned to the deletion. Maintenance must leave it alone instead of failing
// every cycle on it, and still retire the snapshots of live sessions.
func TestEnrollmentMaintenanceSkipsDeletedSessionIDs(t *testing.T) {
	home, store, _, rollout := nativeEnrollmentFixture(t, true)
	oldRunner, oldDiscover, oldDeletions, oldGC := runEnrollmentCommand, discoverEnrollmentSessionStates, discoverEnrollmentSessionDeletions, runEnrollmentStorageGC
	t.Cleanup(func() {
		runEnrollmentCommand, discoverEnrollmentSessionStates, discoverEnrollmentSessionDeletions, runEnrollmentStorageGC = oldRunner, oldDiscover, oldDeletions, oldGC
	})
	discoverEnrollmentSessionStates = func(string) ([]vfs.SessionState, error) {
		return []vfs.SessionState{
			{SessionID: "live", NativeSnapshot: vfs.NativeFile{Path: rollout}},
			{SessionID: "deleted", NativeSnapshot: vfs.NativeFile{Path: rollout}},
		}, nil
	}
	discoverEnrollmentSessionDeletions = func(string) ([]vfs.SessionDeletion, error) {
		return []vfs.SessionDeletion{{SessionID: "deleted"}}, nil
	}
	var retired []string
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if len(args) > 2 && args[1] == "retire-native" {
			retired = append(retired, args[2])
			if args[2] == "deleted" {
				return errors.New("retirement request checkpoint is not in the current state lineage")
			}
		}
		return nil
	}
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		return storage.StorageGCResult{}, nil
	}
	result, err := runEnrollmentMaintenance(context.Background(), home, store, 0, true)
	if err != nil {
		t.Fatalf("maintenance failed on a deleted id: %v", err)
	}
	if !reflect.DeepEqual(retired, []string{"live"}) || result.NativeRetired != 1 || result.NativeCandidates != 1 {
		t.Fatalf("retired=%v result=%+v", retired, result)
	}
}

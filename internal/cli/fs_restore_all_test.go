package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/buildid"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/jstar0/codexfold/internal/service"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

// A session folded by hand with its original removed is only in the store,
// which the removal steps delete next. restore-all has to say so.
func TestRestoreAllNamesSessionsThatAreOnlyInTheStore(t *testing.T) {
	home := t.TempDir()
	store, native := filepath.Join(home, "fold-store"), filepath.Join(home, "fold-native")
	write := func(path, content string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	folded := func(id string, remove bool) string {
		t.Helper()
		path := write(filepath.Join(home, "sessions", id+".jsonl"), "content of "+id+"\n")
		if _, err := fold.Fold(t.Context(), fold.Session{ID: id, RolloutPath: path}, fold.FoldOptions{
			StoreDir: store, Apply: true, RemoveSource: remove, AllowActive: true, FieldThreshold: 4,
		}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	folded("kept", false)
	gone := folded("gone", true)
	folded("moved", true)
	write(filepath.Join(native, "archived_sessions", "other-name.jsonl"), "content of moved\n")
	// The same length is not the same content.
	write(filepath.Join(home, "sessions", "different.jsonl"), "content of help\n")
	folded("served", true)
	if err := os.MkdirAll(filepath.Join(store, "fs", "sessions", "served"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(store, "manifests", "unreadable.json"), "{")

	found, err := storedOnly(t.Context(), home, store, native, func(string) error { return nil })
	if err != nil || !slices.Equal(found, []string{"gone", "unreadable"}) {
		t.Fatalf("only in the store: %q, %v", found, err)
	}
	if err := os.RemoveAll(filepath.Join(store, "fs", "sessions", "served")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(store, "manifests", "served.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(store, "manifests", "unreadable.json")); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) string {
		t.Helper()
		command := NewRootCommand()
		var output strings.Builder
		command.SetOut(&output)
		command.SetErr(io.Discard)
		command.SetArgs(append(args, "--codex-home", home))
		// The service never ran here, so restore-all itself reports an error.
		if err := command.Execute(); (err != nil) != (args[0] == "fs") {
			t.Fatal(err)
		}
		return output.String()
	}
	if output := run("fs", "restore-all"); !strings.Contains(output, "only_in_store=1 ") || !strings.HasSuffix(output, "\ngone\n") {
		t.Fatalf("restore-all said %q", output)
	}
	run("materialize", "gone")
	if content, err := os.ReadFile(gone); err != nil || string(content) != "content of gone\n" {
		t.Fatalf("put back %q, %v", content, err)
	}
	if output := run("fs", "restore-all"); !strings.Contains(output, "only_in_store=0 ") || strings.Count(output, "\n") != 1 {
		t.Fatalf("restore-all said %q", output)
	}
}

// Whoever cancels turning off gets the files folded again, under new records.
// The old ones are no sessions that would be lost.
func TestRestoreAllDoesNotNameSessionsThatWereWrittenBack(t *testing.T) {
	home := t.TempDir()
	store := filepath.Join(home, "fold-store")
	if err := os.MkdirAll(filepath.Join(home, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"back", "back-2", "by-hand-since", "in-store", "in-store-old"} {
		path := filepath.Join(home, "sessions", id+".jsonl")
		if err := os.WriteFile(path, []byte("content of "+id+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := fold.Fold(t.Context(), fold.Session{ID: id, RolloutPath: path}, fold.FoldOptions{
			StoreDir: store, Apply: true, RemoveSource: true, AllowActive: true, FieldThreshold: 4,
		}); err != nil {
			t.Fatal(err)
		}
	}
	retire := func(id, record string) {
		t.Helper()
		directory := filepath.Join(store, "fs", "retired", id+"-1798372121552189801")
		data, err := json.Marshal(vfs.SessionState{SessionID: id, ManifestSHA256: record})
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(os.MkdirAll(directory, 0o700), os.WriteFile(filepath.Join(directory, "state.json"), data, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	record := func(id string) string {
		t.Helper()
		sum, err := buildid.FileSHA256(fold.ManifestPath(store, id))
		if err != nil {
			t.Fatal(err)
		}
		return sum
	}
	retire("back", record("back"))
	// Neither another session's state nor an older record of the same one counts.
	retire("back-2", record("back"))
	retire("by-hand-since", strings.Repeat("0", 64))
	// Nor does a copy that is in the store itself, where `fs rollback` puts it.
	retire("in-store", record("in-store"))
	retire("in-store-old", record("in-store-old"))
	copies := filepath.Join(store, "fs", "fallbacks", "in-store")
	if err := os.MkdirAll(copies, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{copies, filepath.Join(store, "fs", "retired", "in-store-old-1798372121552189801")} {
		if err := os.WriteFile(filepath.Join(folder, "fallback-current.jsonl"), []byte("the only file"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found, err := storedOnly(t.Context(), home, store, filepath.Join(home, "fold-native"), func(string) error { return nil })
	if err != nil || !slices.Equal(found, []string{"back-2", "by-hand-since", "in-store-old", "in-store"}) {
		t.Fatalf("only in the store: %q, %v", found, err)
	}
}

func TestServiceHurriesOnlyWhileFilesAreWrittenBack(t *testing.T) {
	store := filepath.Join(t.TempDir(), "store")
	if err := os.MkdirAll(filepath.Join(store, "fs"), 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(t.TempDir())
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	if err := filesystem.PublishRouteBackfill(map[string]string{"a": "/sessions/a.jsonl"}, nil, true); err != nil {
		t.Fatal(err)
	}
	wake := make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go hurryWhileRestoring(ctx, store, filesystem, wake)
	select {
	case <-wake:
		t.Fatal("woken without a restore")
	case <-time.After(1500 * time.Millisecond):
	}
	if err := os.WriteFile(restoreMarkerPath(store), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		select {
		case <-wake:
		case <-time.After(5 * time.Second):
			t.Fatal("not woken during a restore")
		}
	}
	if err := filesystem.ForgetManagedName("a"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake: // the last one may have been under way
	case <-time.After(300 * time.Millisecond):
	}
	select {
	case <-wake:
		t.Fatal("still woken with nothing left")
	case <-time.After(1500 * time.Millisecond):
	}
}

// The background work may hold a file for a while. One file that is busy must
// not end the restore while others still come back, and one that never comes
// back must not keep it going forever.
func TestRestoreAllGoesOnWhileFilesComeBack(t *testing.T) {
	setMountHealth(t, nil)
	home := t.TempDir()
	store, native := filepath.Join(home, "fold-store"), filepath.Join(home, "fold-native")
	if err := os.MkdirAll(filepath.Join(store, "fs", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"busy": "/sessions/busy", "slow": "/sessions/slow", "stuck": "/sessions/stuck"}
	if err := filesystem.PublishRouteBackfill(names, nil, true); err != nil {
		t.Fatal(err)
	}
	refusals := map[string]int{"busy": 2, "slow": 5, "stuck": 1 << 30}
	var mu sync.Mutex // Several files are written back at a time.
	oldRunner, oldPatience, oldPause := runEnrollmentCommand, restorePatience, restorePause
	t.Cleanup(func() { runEnrollmentCommand, restorePatience, restorePause = oldRunner, oldPatience, oldPause })
	restorePatience, restorePause = 100*time.Millisecond, 20*time.Millisecond
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if args[1] != "rollback" {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		if refusals[args[2]]--; refusals[args[2]] >= 0 {
			return errors.New("busy")
		}
		return filesystem.ForgetManagedName(args[2])
	}
	result, err := restoreAll(t.Context(), home, store, filepath.Join(home, "fold-fs"), native, true)
	if err == nil || len(result.Failed) != 1 || result.Ready {
		t.Fatalf("restore = %+v, %v", result, err)
	}
	if want := filepath.Join(home, "sessions", "stuck") + ": busy"; !slices.Equal(result.failedFiles, []string{want}) {
		t.Fatalf("failed files = %q, want %q", result.failedFiles, want)
	}
	if slices.Sort(result.Restored); !slices.Equal(result.Restored, []string{"busy", "slow"}) {
		t.Fatalf("restored = %v", result.Restored)
	}
}

// The service answers all files that wait for it in one round, so a round must
// not go by for each of them.
func TestRestoreAllWaitsForSeveralFilesAtOnce(t *testing.T) {
	setMountHealth(t, nil)
	home := t.TempDir()
	store, native := filepath.Join(home, "fold-store"), filepath.Join(home, "fold-native")
	if err := os.MkdirAll(filepath.Join(store, "fs", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{"one": "/sessions/one", "two": "/sessions/two", "three": "/sessions/three"}
	if err := filesystem.PublishRouteBackfill(names, nil, true); err != nil {
		t.Fatal(err)
	}
	oldRunner := runEnrollmentCommand
	t.Cleanup(func() { runEnrollmentCommand = oldRunner })
	var waiting sync.WaitGroup
	waiting.Add(len(names))
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if args[1] != "rollback" {
			return nil
		}
		if size, err := strconv.ParseInt(args[len(args)-1], 10, 64); args[len(args)-2] != "--store-bytes" || err != nil || size <= 0 {
			return fmt.Errorf("every file would measure the store again: %q", args)
		}
		waiting.Done()
		together := make(chan struct{})
		go func() { waiting.Wait(); close(together) }()
		select {
		case <-together:
			return filesystem.ForgetManagedName(args[2])
		case <-time.After(10 * time.Second):
			return errors.New("the others did not start")
		}
	}
	result, err := restoreAll(t.Context(), home, store, filepath.Join(home, "fold-fs"), native, true)
	if err != nil || len(result.Restored) != len(names) || !result.Ready {
		t.Fatalf("restore = %+v, %v", result, err)
	}
}

// Without its mount the service answers no file any more. Each of them would wait
// for it, one after another, so the rest is written back without the mount.
func TestRestoreAllGoesOnWhenTheMountGoesAwayInTheMiddle(t *testing.T) {
	home := t.TempDir()
	store, native := filepath.Join(home, "fold-store"), filepath.Join(home, "fold-native")
	lock, err := service.AcquireProcessLock(filepath.Join(store, "fs", "service.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := os.MkdirAll(filepath.Join(store, "fs", "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for i := range 200 {
		names[fmt.Sprint("file-", i)] = fmt.Sprint("/sessions/", i)
	}
	if err := filesystem.PublishRouteBackfill(names, nil, true); err != nil {
		t.Fatal(err)
	}
	setMountHealth(t, nil)
	var gone atomic.Bool
	mountHealthProbe = func(string) error {
		if gone.Load() {
			return errors.New("nothing is mounted")
		}
		return nil
	}
	oldRunner, oldLook, oldPause, oldPatience := runEnrollmentCommand, restoreLook, restorePause, mountPatience
	t.Cleanup(func() {
		runEnrollmentCommand, restoreLook, restorePause, mountPatience = oldRunner, oldLook, oldPause, oldPatience
	})
	restoreLook, restorePause, mountPatience = 10*time.Millisecond, 10*time.Millisecond, 50*time.Millisecond
	var inVain atomic.Int32
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if args[1] != "rollback" {
			return nil
		}
		if !slices.Contains(args, "--without-mount") && gone.Swap(true) {
			inVain.Add(1)
			time.Sleep(100 * time.Millisecond)
			return errors.New("the mount does not answer")
		}
		return filesystem.ForgetManagedName(args[2])
	}
	result, err := restoreAll(t.Context(), home, store, filepath.Join(home, "fold-fs"), native, true)
	if err != nil || len(result.Restored) != len(names) || !result.Ready {
		t.Fatalf("restored %d of %d, ready %t, %v", len(result.Restored), len(names), result.Ready, err)
	}
	if count := inVain.Load(); count > 100 {
		t.Fatalf("%d files waited for a mount that was gone", count)
	}
}

// The size of the store may come from the caller. Free space is still looked up
// for every file, and the limit for the store holds.
func TestAFileIsNotWrittenBackWithoutRoom(t *testing.T) {
	home, store, native := fsFixture(t, true)
	manifest, err := fold.LoadManifest(store, "session")
	if err != nil {
		t.Fatal(err)
	}
	original, err := hashPath(native)
	if err != nil {
		t.Fatal(err)
	}
	managed, resolver, err := openManagedSession(t.Context(), store, vfs.SessionState{SessionID: "session", ManifestPath: fold.ManifestPath(store, "session"), NativeSnapshot: original})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(managed.Close(), resolver.Close()); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, "back.jsonl")
	rollback := func(storeBytes int64) error {
		command := NewRootCommand()
		command.SetOut(io.Discard)
		command.SetErr(io.Discard)
		command.SetArgs([]string{"fs", "rollback", "session", "--codex-home", home, "--store", store, "--to", target, "--apply", "--store-bytes", strconv.FormatInt(storeBytes, 10)})
		return command.Execute()
	}
	usual := storage.DefaultLimits
	defer func() { storage.DefaultLimits = usual }()
	full := usual
	full.FreeSpaceReserveBytes = math.MaxInt64 / 2
	for name, try := range map[string]struct {
		limits storage.Limits
		bytes  int64
	}{"a full disk": {full, 1}, "a full store": {usual, usual.MaxPhysicalBytes}} {
		storage.DefaultLimits = try.limits
		if err := rollback(try.bytes); !errors.Is(err, storage.ErrBudgetExceeded) {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s: a file was written: %v", name, err)
		}
	}
	storage.DefaultLimits = usual
	if err := rollback(1); err != nil {
		t.Fatal(err)
	}
	if back, err := hashPath(target); err != nil || back.SHA256 != manifest.Source.SHA256 {
		t.Fatalf("written back: %+v %v", back, err)
	}
}

// Files take their space one after another: while one is being written, a second
// one is not checked against space that will be gone.
func TestOneFileIsWrittenBackAtATime(t *testing.T) {
	store := t.TempDir()
	first, err := waitToWriteBack(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() {
		turn, err := waitToWriteBack(t.Context(), store)
		second <- errors.Join(err, turn.Close())
	}()
	select {
	case err := <-second:
		t.Fatalf("a second file was written at the same time: %v", err)
	case <-time.After(1500 * time.Millisecond):
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
}

// Many deletions may be waiting, one after another. Turning off goes on as long
// as they become fewer.
func TestRestoreAllWaitsWhileDeletionsBecomeFewer(t *testing.T) {
	setMountHealth(t, nil)
	oldRunner, oldPause, oldClock := runEnrollmentCommand, restorePause, deletionClock
	t.Cleanup(func() { runEnrollmentCommand, restorePause, deletionClock = oldRunner, oldPause, oldClock })
	runEnrollmentCommand = func(context.Context, []string) error { return nil }
	restorePause = time.Millisecond
	home := t.TempDir()
	store := filepath.Join(home, "fold-store")
	var names, waiting []string
	for i := range 4 {
		id := fmt.Sprintf("deleted-%d", i)
		deleted := filepath.Join(store, "fs", "sessions", id)
		if err := os.MkdirAll(deleted, 0o700); err != nil {
			t.Fatal(err)
		}
		names = append(names, fmt.Sprintf(`"%s":{"path":"","origin":"/sessions/%s.jsonl","last":"/sessions/%s.jsonl"}`, id, id, id))
		waiting = append(waiting, deleted)
	}
	if err := os.WriteFile(filepath.Join(store, "fs", "namespace.json"), []byte(`{"version":2,"names":{`+strings.Join(names, ",")+`},"complete":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	// Each look at the clock finds that most of the time is over, and that one
	// more deletion has ended. All of them take longer than the time for one.
	now := time.Now()
	started := now
	deletionClock = func() time.Time {
		now = now.Add(restorePatience * 9 / 10)
		if len(waiting) != 0 {
			if err := os.Remove(waiting[0]); err != nil {
				t.Error(err)
			}
			waiting = waiting[1:]
		}
		return now
	}
	result, err := restoreAll(t.Context(), home, store, filepath.Join(home, "fold-fs"), filepath.Join(home, "fold-native"), true)
	if err != nil || !result.Ready {
		t.Fatalf("%+v, %v", result, err)
	}
	if took := now.Sub(started); took <= 2*restorePatience {
		t.Fatalf("it took only %s, which proves nothing", took)
	}
}

// The service takes a deleted file away in steps. Turning off waits for that
// instead of asking for another try, but not forever.
func TestRestoreAllWaitsForADeletionUnderWay(t *testing.T) {
	setMountHealth(t, nil)
	oldRunner, oldPatience, oldPause := runEnrollmentCommand, restorePatience, restorePause
	t.Cleanup(func() { runEnrollmentCommand, restorePatience, restorePause = oldRunner, oldPatience, oldPause })
	runEnrollmentCommand = func(context.Context, []string) error { return nil }
	for finishes, patience := range map[bool]time.Duration{true: time.Minute, false: 50 * time.Millisecond} {
		restorePatience, restorePause = patience, 10*time.Millisecond
		home := t.TempDir()
		store := filepath.Join(home, "fold-store")
		deleted := filepath.Join(store, "fs", "sessions", "deleted")
		if err := os.MkdirAll(deleted, 0o700); err != nil {
			t.Fatal(err)
		}
		names := `{"version":2,"names":{"deleted":{"path":"","origin":"/sessions/deleted.jsonl","last":"/sessions/deleted.jsonl"}},"complete":true}`
		if err := os.WriteFile(filepath.Join(store, "fs", "namespace.json"), []byte(names), 0o600); err != nil {
			t.Fatal(err)
		}
		if finishes {
			time.AfterFunc(200*time.Millisecond, func() { _ = os.Remove(deleted) })
		}
		result, err := restoreAll(t.Context(), home, store, filepath.Join(home, "fold-fs"), filepath.Join(home, "fold-native"), true)
		if result.Ready != finishes || (err == nil) != finishes {
			t.Fatalf("finishes %t: %+v, %v", finishes, result, err)
		}
	}
}

func TestPlainReason(t *testing.T) {
	for reason, want := range map[string]string{
		"busy": "busy",
		"fs rollback one --apply: exit status 1: error: the file is open":                                              "the file is open",
		"fs rollback one: exit status 1: error: storage budget exceeded: fs-rollback rejected by [free-space-reserve]": "there is not enough room on the disk beyond the space that CodexFold always leaves free",
	} {
		if got := plainReason(reason); got != want {
			t.Errorf("plainReason(%q) = %q, want %q", reason, got, want)
		}
	}
}

// Background cleanup holds the writer of every session for as long as it runs.
// It must make way when a file is written back, or turning CodexFold off fails.
func TestWritingAFileBackMakesCleanupGiveWay(t *testing.T) {
	home, store, native := fsFixture(t, true)
	original, err := hashPath(native)
	if err != nil {
		t.Fatal(err)
	}
	managed, resolver, err := openManagedSession(t.Context(), store, vfs.SessionState{SessionID: "session", ManifestPath: fold.ManifestPath(store, "session"), NativeSnapshot: original})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(managed.Close(), resolver.Close()); err != nil {
		t.Fatal(err)
	}
	cleanup, err := storage.AcquireManagedSessionDeletionGuard(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() {
		<-cleanup.Context().Done()
		ended <- cleanup.Close()
	}()
	target := filepath.Join(home, "back.jsonl")
	command := NewRootCommand()
	command.SetOut(io.Discard)
	command.SetErr(io.Discard)
	command.SetArgs([]string{"fs", "rollback", "session", "--codex-home", home, "--store", store, "--to", target, "--apply"})
	if err := command.Execute(); err != nil {
		t.Fatal(err)
	}
	if err := <-ended; err != nil {
		t.Fatal(err)
	}
	if back, err := hashPath(target); err != nil || back.SHA256 != original.SHA256 {
		t.Fatalf("written back: %+v %v", back, err)
	}
}

// setMountHealth replaces the look at the mount.
func setMountHealth(t *testing.T, err error) {
	t.Helper()
	old := mountHealthProbe
	t.Cleanup(func() { mountHealthProbe = old })
	mountHealthProbe = func(string) error { return err }
}

// runCommandsInProcess runs what would be a child process in this one.
func runCommandsInProcess(t *testing.T) {
	t.Helper()
	old := runEnrollmentCommand
	t.Cleanup(func() { runEnrollmentCommand = old })
	runEnrollmentCommand = func(ctx context.Context, args []string) error {
		root := NewRootCommand()
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		return root.ExecuteContext(ctx)
	}
}

// The way out has to work when nothing can be mounted, and when the service
// does not run at all.
func TestRestoreAllWritesFilesBackWithoutAMount(t *testing.T) {
	file := newFoldedFile(t, 1<<20)
	file.write([]byte("{\"written\":\"after folding\"}\n"), len(file.content))
	if err := file.filesystem.CloseSessions(); err != nil {
		t.Fatal(err)
	}
	setMountHealth(t, errors.New("nothing is mounted"))
	runCommandsInProcess(t)
	native := filepath.Join(file.home, "fold-native")

	// A service that runs, whatever its mount does, answers itself.
	lock, err := service.AcquireProcessLock(filepath.Join(file.store, "fs", "service.lock"))
	if err != nil {
		t.Fatal(err)
	}
	oldPatience := mountPatience
	t.Cleanup(func() { mountPatience = oldPatience })
	mountPatience = 200 * time.Millisecond
	owner := &mountlessService{home: file.home, store: file.store, mount: filepath.Join(file.home, "fold-fs"), nativeRoot: native}
	if withoutMount, err := owner.takeOver(t.Context()); err != nil || !withoutMount || owner.ended != nil {
		t.Fatalf("a second service was started: %t, %v", withoutMount, err)
	}
	// The time to mount is waited for once, not before every round.
	mountPatience = time.Minute
	owner.other.heldSince = owner.other.heldSince.Add(-time.Minute)
	began := time.Now()
	if withoutMount, err := owner.takeOver(t.Context()); err != nil || !withoutMount || time.Since(began) > 30*time.Second {
		t.Fatalf("the second round: %t, %v after %s", withoutMount, err, time.Since(began))
	}
	// It tries to mount, fails, and lets go of its lock before the next try.
	time.AfterFunc(300*time.Millisecond, func() { _ = lock.Close() })

	result, err := restoreAll(t.Context(), file.home, file.store, filepath.Join(file.home, "fold-fs"), native, true)
	if err != nil || !result.Ready || len(result.Restored) != 1 || len(result.Failed) != 0 {
		t.Fatalf("restore = %+v, %v", result, err)
	}
	if got, err := os.ReadFile(filepath.Join(native, filepath.FromSlash(file.route))); err != nil || !bytes.Equal(got, file.content) {
		t.Fatalf("written back: %d bytes, want %d, %v", len(got), len(file.content), err)
	}
	// The next service may start.
	if lock, err = service.AcquireProcessLock(filepath.Join(file.store, "fs", "service.lock")); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	// Running it again finds nothing to do.
	if result, err := restoreAll(t.Context(), file.home, file.store, filepath.Join(file.home, "fold-fs"), native, true); err != nil || !result.Ready {
		t.Fatalf("restore again = %+v, %v", result, err)
	}
}

// On macOS nothing takes away a mount that hangs, so it is still silent at the
// end. That is no error when every file is back.
func TestRestoreAllSucceedsWhileTheMountIsSilent(t *testing.T) {
	file := newFoldedFile(t, 1<<16)
	if err := file.filesystem.CloseSessions(); err != nil {
		t.Fatal(err)
	}
	// This one has its file as well, and only its path leads through the mount.
	native := filepath.Join(file.home, "fold-native")
	path := filepath.Join(native, "sessions", "by-hand.jsonl")
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte("folded by hand\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join(file.home, "fold-fs", "sessions"), filepath.Join(file.home, "sessions"))
	if _, err := fold.Fold(t.Context(), fold.Session{ID: "by-hand", RolloutPath: path}, fold.FoldOptions{
		StoreDir: file.store, Apply: true, AllowActive: true, FieldThreshold: 4,
	}); err != nil {
		t.Fatal(err)
	}
	manifest, err := fold.LoadManifest(file.store, "by-hand")
	if err != nil {
		t.Fatal(err)
	}
	manifest.Session.RolloutPath = filepath.Join(file.home, "sessions", "by-hand.jsonl")
	if err := writeJSONAtomically(fold.ManifestPath(file.store, "by-hand"), manifest); err != nil {
		t.Fatal(err)
	}
	setMountHealth(t, fmt.Errorf("probe: %w", mountid.ErrSilent))
	runCommandsInProcess(t)
	restore := func() (string, error) {
		command := NewRootCommand()
		var output strings.Builder
		command.SetOut(&output)
		command.SetErr(io.Discard)
		command.SetArgs([]string{"fs", "restore-all", "--apply", "--codex-home", file.home, "--store", file.store, "--native-root", native})
		err := command.Execute()
		return output.String(), err
	}
	if output, err := restore(); err != nil || !strings.Contains(output, " restored=1 failed=0 ") || !strings.Contains(output, " only_in_store=0 ready_to_deactivate=true") {
		t.Fatalf("restore-all said %q, %v", output, err)
	}
	if got, err := os.ReadFile(filepath.Join(native, filepath.FromSlash(file.route))); err != nil || !bytes.Equal(got, file.content) {
		t.Fatalf("written back: %d bytes, want %d, %v", len(got), len(file.content), err)
	}
	// Without the file nobody can say whether the mount shows it somewhere.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if output, err := restore(); !errors.Is(err, mountid.ErrSilent) {
		t.Fatalf("restore-all said %q, %v", output, err)
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("this account may not make links")
		}
		t.Fatal(err)
	}
}

func TestLeadsInto(t *testing.T) {
	home := t.TempDir()
	mount := filepath.Join(home, "fold-fs")
	// A plain folder stands for the mount, so that looking into it would show.
	for _, folder := range []string{filepath.Join(mount, "sessions"), filepath.Join(home, "other")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	symlink(t, filepath.Join(mount, "sessions"), filepath.Join(home, "sessions"))
	symlink(t, "sessions", filepath.Join(home, "twice"))
	symlink(t, "other", filepath.Join(home, "elsewhere"))
	symlink(t, "circle", filepath.Join(home, "circle"))
	for path, want := range map[string]bool{
		"fold-fs":               true,
		"fold-fs/sessions/a":    true,
		"sessions/2026/a":       true,
		"twice/a":               true,
		"circle/a":              true,
		"other/a":               false,
		"elsewhere/a":           false,
		"missing/fold-fs":       false,
		"fold-fs-not/a":         false,
		"other/../sessions/a":   true,
		"elsewhere/../fold-fs/": true,
	} {
		if got := leadsInto(filepath.Join(home, filepath.FromSlash(path)), mount); got != want {
			t.Errorf("%s: %t, want %t", path, got, want)
		}
	}
	if leadsInto("relative", mount) != true {
		t.Error("nobody knows where a relative path leads")
	}
}

// The command was killed after it wrote the file and before it asked the service
// to give the session up. The next one goes on. A file that somebody else put
// there stays, and so does the session.
func TestRestoreAllGoesOnAfterItWasKilled(t *testing.T) {
	for name, changed := range map[string]bool{"its own copy": false, "another file": true} {
		t.Run(name, func(t *testing.T) {
			file := newFoldedFile(t, 1<<16)
			file.write([]byte("written after folding\n"), len(file.content))
			native := filepath.Join(file.home, "fold-native")
			path := filepath.Join(native, filepath.FromSlash(file.route))
			session, resolver, err := openManagedNamespaceSession(t.Context(), file.store, file.state())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := session.MaterializeCurrent(t.Context(), path, true); err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(resolver.Close(), file.filesystem.CloseSessions()); err != nil {
				t.Fatal(err)
			}
			want := file.content
			if changed {
				want = []byte("somebody else's")
				if err := os.WriteFile(path, want, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := writeJSONAtomically(restoreMarkerPath(file.store), map[string]string{}); err != nil {
				t.Fatal(err)
			}
			setMountHealth(t, errors.New("nothing is mounted"))
			runCommandsInProcess(t)
			result, err := restoreAll(t.Context(), file.home, file.store, filepath.Join(file.home, "fold-fs"), native, true)
			if (err != nil) != changed || result.Ready == changed {
				t.Fatalf("restore = %+v, %v", result, err)
			}
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("the file has %d bytes, want %d, %v", len(got), len(want), err)
			}
			if states, err := vfs.DiscoverSessionStates(file.store); err != nil || (len(states) == 1) != changed {
				t.Fatalf("sessions left = %d, %v", len(states), err)
			}
		})
	}
}

// Without a mount, no service may start as long as files are written back.
func TestOnlyOneServiceWhileFilesAreWrittenBackWithoutAMount(t *testing.T) {
	file := newFoldedFile(t, 1<<16)
	if err := file.filesystem.CloseSessions(); err != nil {
		t.Fatal(err)
	}
	setMountHealth(t, errors.New("nothing is mounted"))
	owner := &mountlessService{home: file.home, store: file.store, mount: filepath.Join(file.home, "fold-fs"), nativeRoot: filepath.Join(file.home, "fold-native")}
	if withoutMount, err := owner.takeOver(t.Context()); err != nil || !withoutMount || owner.ended == nil {
		t.Fatalf("no service was started: %t, %v", withoutMount, err)
	}
	setMountHealth(t, nil) // the mount would come back now
	if withoutMount, err := owner.takeOver(t.Context()); err != nil || !withoutMount {
		t.Fatalf("the session changed hands: %t, %v", withoutMount, err)
	}
	if _, err := service.AcquireProcessLock(filepath.Join(file.store, "fs", "service.lock")); !errors.Is(err, service.ErrProcessLockHeld) {
		t.Fatalf("a second service could start: %v", err)
	}
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}
	if withoutMount, err := owner.takeOver(t.Context()); err != nil || withoutMount {
		t.Fatalf("a healthy mount was not used: %t, %v", withoutMount, err)
	}
}

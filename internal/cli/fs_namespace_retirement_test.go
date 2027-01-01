package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

func namespaceReplacementFixture(t *testing.T) (*mountfs.Filesystem, string, string, []byte) {
	t.Helper()
	store, native := t.TempDir(), t.TempDir()
	route := "/sessions/rollout.jsonl"
	source := filepath.Join(t.TempDir(), "original")
	if err := os.WriteFile(source, []byte("{\"original\":true}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := fold.Fold(context.Background(), fold.Session{ID: "logical", RolloutPath: source}, fold.FoldOptions{StoreDir: store, Apply: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pack.Build(context.Background(), store, pack.BuildOptions{}); err != nil {
		t.Fatal(err)
	}
	manifest, err := fold.LoadManifest(store, "logical")
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := retainCanonicalSnapshot(context.Background(), store, "logical", vfs.NativeFile{Path: source, Bytes: result.SourceBytes, SHA256: result.SourceSHA256}, nil)
	if err != nil {
		t.Fatal(err)
	}
	session, err := vfs.OpenSession(context.Background(), vfs.SessionOptions{Root: store, ManifestPath: fold.ManifestPath(store, "logical"), Manifest: manifest, Reader: mountfs.NamespaceReader(store, nil), NativeSnapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	if err := filesystem.AddSessionAt("logical", route, session); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { filesystem.CloseSessions() })
	if err := os.MkdirAll(filepath.Join(native, "sessions"), 0700); err != nil {
		t.Fatal(err)
	}
	want := []byte("{\"replacement\":true}\n")
	if err := os.WriteFile(filepath.Join(native, "sessions", ".rebind"), want, 0600); err != nil {
		t.Fatal(err)
	}
	if errno := filesystem.Rename(route, route+".bak"); errno != 0 {
		t.Fatal(errno)
	}
	if errno := filesystem.Rename("/sessions/.rebind", route); errno != 0 {
		t.Fatal(errno)
	}
	return filesystem, store, native, want
}

// Two that work in the store at once stop each other. So folding waits for the
// enrollment cycle, and follows soon after it.
func TestReplacementsAreFoldedAfterTheEnrollmentCycle(t *testing.T) {
	filesystem, store, native, _ := namespaceReplacementFixture(t)
	folded := func() bool {
		_, err := os.Lstat(filepath.Join(native, "sessions", "rollout.jsonl"))
		return errors.Is(err, os.ErrNotExist)
	}
	ctx, cancel := context.WithCancel(t.Context())
	storeMaintenanceMu.Lock()
	done := startNamespaceRetirement(ctx, filesystem, store, func() bool { return true }, io.Discard)
	defer func() { cancel(); <-done }()
	time.Sleep(1500 * time.Millisecond)
	during := folded()
	storeMaintenanceMu.Unlock()
	if during {
		t.Fatal("folded in the middle of a cycle")
	}
	// The next regular pass would come only after ten seconds.
	for end := time.Now().Add(5 * time.Second); !folded(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not folded after the cycle")
		}
	}
}

// replacedFileFixture has a folded file whose name another file took.
func replacedFileFixture(t *testing.T) (*mountfs.Filesystem, string) {
	t.Helper()
	filesystem, store, native, _ := namespaceReplacementFixture(t)
	if err := os.WriteFile(filepath.Join(native, "sessions", ".next"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if errno := filesystem.Rename("/sessions/.next", "/sessions/rollout.jsonl.bak"); errno != 0 {
		t.Fatal(errno)
	}
	return filesystem, store
}

// Turning CodexFold off ends only when the records of replaced files are gone.
// Background cleanup holds the writer of every session, and must make way.
func TestTheRecordOfAReplacedFileGoesSoonWhileEverythingIsRestored(t *testing.T) {
	filesystem, store := replacedFileFixture(t)
	filesystem.SetFoldPaused(func() bool { return restoreAllInProgress(store) })
	if err := writeJSONAtomically(restoreMarkerPath(store), map[string]string{}); err != nil {
		t.Fatal(err)
	}
	cleanup, err := storage.AcquireManagedSessionDeletionGuard(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := startNamespaceRetirement(ctx, filesystem, store, func() bool { return true }, io.Discard)
	defer func() { cancel(); <-done }()
	select {
	case <-cleanup.Context().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("cleanup was not asked to make way")
	}
	if err := cleanup.Close(); err != nil {
		t.Fatal(err)
	}
	// The next regular pass would come only after ten seconds.
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if deletions, err := vfs.DiscoverSessionDeletions(store); err != nil {
			t.Fatal(err)
		} else if len(deletions) != 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the record of the replaced file is still there")
		}
	}
}

// The same for a record whose deletion has begun.
func TestADeletionMakesCleanupGiveWayOnlyWhileEverythingIsRestored(t *testing.T) {
	for _, restoring := range []bool{false, true} {
		filesystem, store := replacedFileFixture(t)
		if err := filesystem.RetireReplacedFiles(t.Context()); err != nil {
			t.Fatal(err)
		}
		if restoring {
			if err := writeJSONAtomically(restoreMarkerPath(store), map[string]string{}); err != nil {
				t.Fatal(err)
			}
		}
		cleanup, err := storage.AcquireManagedSessionDeletionGuard(t.Context(), store)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup.Close()
		clear := func() {
			t.Helper()
			if _, err := reconcileManagedSessionDeletions(store, filesystem, true, map[string]uint64{}, map[string]string{}, map[string]string{}); err != nil {
				t.Fatal(err)
			}
		}
		clear()
		select {
		case <-cleanup.Context().Done():
			if !restoring {
				t.Fatal("cleanup was interrupted although nobody waits")
			}
		case <-time.After(time.Second):
			if restoring {
				t.Fatal("cleanup was not asked to make way")
			}
		}
		if err := cleanup.Close(); err != nil {
			t.Fatal(err)
		}
		clear()
		if _, err := os.Lstat(filepath.Join(store, "fs", "sessions", "logical")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the record is still there: %v", err)
		}
	}
}

func TestRestBetweenFolds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, test := range []struct{ worked, want time.Duration }{
			{500 * time.Millisecond, time.Second},
			{8 * time.Second, 10 * time.Second},
		} {
			start := time.Now()
			restAfterWork(t.Context(), test.worked)
			if got := time.Since(start); got != test.want {
				t.Fatalf("after %v of work rested %v, want %v", test.worked, got, test.want)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		start := time.Now()
		restAfterWork(ctx, 8*time.Second)
		if got := time.Since(start); got != time.Second {
			t.Fatalf("rest lasted %v after cancellation at one second", got)
		}
	})
}

func TestNamespaceReplacementUsesRetainedSnapshotAndLooseReader(t *testing.T) {
	filesystem, store, native, want := namespaceReplacementFixture(t)
	if err := filesystem.FoldNativeReplacements(context.Background(), func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
		return prepareNamespaceReplacement(ctx, store, source, id)
	}); err != nil {
		t.Fatal(err)
	}
	routes, err := mountfs.ManagedNamespaceRoutes(store)
	if err != nil {
		t.Fatal(err)
	}
	var current string
	for id, route := range routes {
		if route == "/sessions/rollout.jsonl" {
			current = id
		}
	}
	if current == "" || current == "logical" {
		t.Fatalf("replacement identity: %s", current)
	}
	state, err := managedState(store, current)
	if err != nil {
		t.Fatal(err)
	}
	if changed, err := recoverInterruptedCanonicalMigration(t.TempDir(), store, native, state); err != nil || changed {
		t.Fatalf("namespace inode was mistaken for a SQLite migration: %t %v", changed, err)
	}
	if state.NativeSnapshot.Path == filepath.Join(native, "sessions", "rollout.jsonl") {
		t.Fatal("cutover reused mutable native source as proof")
	}
	if got, err := os.ReadFile(state.NativeSnapshot.Path); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("retained snapshot mismatch: %v", err)
	}
	if _, err := os.Stat(filepath.Join(native, "sessions", "rollout.jsonl")); !os.IsNotExist(err) {
		t.Fatal("native source was not removed")
	}
	reopened, resolver, err := openManagedNamespaceSession(context.Background(), store, state)
	if err != nil {
		t.Fatal(err)
	}
	defer resolver.Close()
	reader, err := reopened.OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	got := make([]byte, len(want))
	if n, err := reader.ReadAt(context.Background(), got, 0); err != nil || n != len(want) || !bytes.Equal(got, want) {
		t.Fatalf("reopened replacement: n=%d err=%v", n, err)
	}

	// Enrollment scans the native tree; the replacement's path stays managed.
	excluded, err := mountfs.EnrollmentExcludedRoutes(store)
	if err != nil {
		t.Fatal(err)
	}
	if !excluded["/sessions/rollout.jsonl"] {
		t.Fatalf("replacement path is not excluded from enrollment: %v", excluded)
	}
}

func TestNamespaceReplacementHonorsDisabledPolicy(t *testing.T) {
	filesystem, store, native, want := namespaceReplacementFixture(t)
	if err := enroll.SaveControl(enroll.ControlPath(store), enroll.Control{Enabled: false, Interval: time.Minute, StableFor: time.Hour}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var diagnostics bytes.Buffer
	done := startNamespaceRetirement(ctx, filesystem, store, func() bool { return resolveEnrollmentControl(enrollmentFlags{storeDir: store}, time.Minute).Enabled }, &diagnostics)
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done
	if got, err := os.ReadFile(filepath.Join(native, "sessions", "rollout.jsonl")); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("disabled policy folded/replaced native source: %v", err)
	}
	if diagnostics.Len() != 0 {
		t.Fatal(diagnostics.String())
	}
}

// A file that was replaced is deleted for good later, in the background. By then
// its name belongs to another file, which that must not hide.
func TestTheDeletionOfAReplacedFileLeavesItsNameAlone(t *testing.T) {
	name, content := "/sessions/rollout.jsonl.bak", []byte("{\"new\":true}\n")
	create := func(t *testing.T, filesystem *mountfs.Filesystem, name string) {
		t.Helper()
		handle, errno := filesystem.Open(name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
		if errno != 0 {
			t.Fatal(errno)
		}
		if _, errno := filesystem.Write(handle, content, 0); errno != 0 {
			t.Fatal(errno)
		}
		if errno := filesystem.Release(handle); errno != 0 {
			t.Fatal(errno)
		}
	}
	for title, use := range map[string]func(*testing.T, *mountfs.Filesystem, string, string){
		"used by a new file": func(t *testing.T, filesystem *mountfs.Filesystem, _, _ string) {
			if errno := filesystem.Unlink(name); errno != 0 {
				t.Fatal(errno)
			}
			create(t, filesystem, name)
		},
		"used by a file that was folded and unfolded": func(t *testing.T, filesystem *mountfs.Filesystem, store, native string) {
			folded := ""
			if err := filesystem.FoldNativeReplacements(t.Context(), func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
				if filepath.Base(source) == filepath.Base(name) {
					folded = id
				}
				return prepareNamespaceReplacement(ctx, store, source, id)
			}); err != nil || folded == "" {
				t.Fatalf("folded=%q err=%v", folded, err)
			}
			if err := filesystem.RemoveSession(folded); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(native, name), content, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := filesystem.ForgetManagedName(folded); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(title, func(t *testing.T) {
			filesystem, store, native, _ := namespaceReplacementFixture(t)
			create(t, filesystem, "/sessions/.next")
			if errno := filesystem.Rename("/sessions/.next", name); errno != 0 {
				t.Fatal(errno)
			}
			use(t, filesystem, store, native)
			if err := filesystem.RetireReplacedFiles(t.Context()); err != nil {
				t.Fatal(err)
			}
			deletions, err := vfs.DiscoverSessionDeletions(store)
			if err != nil || len(deletions) != 1 || deletions[0].SessionID != "logical" {
				t.Fatalf("deletions=%+v err=%v", deletions, err)
			}
			restarted := mountfs.NewCanonical()
			restarted.SetNativeRoot(native)
			if err := restarted.SetManagedStore(store); err != nil {
				t.Fatal(err)
			}
			for when, filesystem := range map[string]*mountfs.Filesystem{"before": filesystem, "after": restarted} {
				if err := filesystem.HideDeletedSessionAt("logical", deletions[0].Route); err != nil {
					t.Fatal(err)
				}
				if attribute, errno := filesystem.Getattr(name); errno != 0 || attribute.Size != int64(len(content)) {
					t.Errorf("%s a restart: %+v %v", when, attribute, errno)
				}
			}
		})
	}
}

// The snapshot of a fold is a hard link to the file. If the fold is given up,
// people go on writing to that file, and the snapshot would change with it.
func TestAReplacementThatChangesWhileItIsFoldedLeavesNothingBehind(t *testing.T) {
	broken := errors.New("broken")
	for name, fail := range map[string]error{"changed": nil, "failed": broken} {
		t.Run(name, func(t *testing.T) {
			filesystem, store, native, want := namespaceReplacementFixture(t)
			filesystem.SetPreparedDiscard(func(id string) error { return discardEnrollmentArtifacts(store, id) })
			source := filepath.Join(native, "sessions", "rollout.jsonl")
			prepared := ""
			err := filesystem.FoldNativeReplacements(t.Context(), func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
				session, closer, err := prepareNamespaceReplacement(ctx, store, source, id)
				if err != nil {
					return nil, nil, err
				}
				prepared = id
				if fail != nil {
					return nil, nil, errors.Join(fail, closer.Close())
				}
				want = append(want, "{\"more\":true}\n"...)
				return session, closer, os.WriteFile(source, want, 0o600)
			})
			if !errors.Is(err, fail) || prepared == "" {
				t.Fatalf("prepared=%q err=%v", prepared, err)
			}
			for _, path := range []string{
				filepath.Join(store, "fs", "sessions", prepared), filepath.Join(store, "fs", "snapshots", prepared), fold.ManifestPath(store, prepared),
			} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s is still there: %v", path, err)
				}
			}
			namespace, err := os.ReadFile(filepath.Join(store, "fs", "namespace.json"))
			if err != nil || bytes.Contains(namespace, []byte(prepared)) {
				t.Errorf("the given up fold is still recorded: %v\n%s", err, namespace)
			}
			if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, want) {
				t.Errorf("the file changed: %q %v", got, err)
			}
		})
	}
}

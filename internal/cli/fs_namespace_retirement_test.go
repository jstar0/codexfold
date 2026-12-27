package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/pack"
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

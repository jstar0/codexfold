package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/mountfs"
)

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
	oldRunner, oldPatience, oldPause := runEnrollmentCommand, restorePatience, restorePause
	t.Cleanup(func() { runEnrollmentCommand, restorePatience, restorePause = oldRunner, oldPatience, oldPause })
	restorePatience, restorePause = 100*time.Millisecond, 20*time.Millisecond
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		if args[1] != "rollback" {
			return nil
		}
		if refusals[args[2]]--; refusals[args[2]] >= 0 {
			return errors.New("busy")
		}
		return filesystem.ForgetManagedName(args[2])
	}
	result, err := restoreAll(t.Context(), home, store, filepath.Join(home, "fold-fs"), native, true)
	if err == nil || len(result.Failed) != 1 || result.Ready {
		t.Fatalf("restore = %+v, %v", result, err)
	}
	if slices.Sort(result.Restored); !slices.Equal(result.Restored, []string{"busy", "slow"}) {
		t.Fatalf("restored = %v", result.Restored)
	}
}

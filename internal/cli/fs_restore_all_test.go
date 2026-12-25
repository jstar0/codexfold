package cli

import (
	"context"
	"os"
	"path/filepath"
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

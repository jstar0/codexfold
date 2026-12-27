package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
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

	found, err := storedOnly(t.Context(), home, store, native)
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

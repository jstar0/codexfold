//go:build darwin

package mountfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestNativeNamespaceSnapshotRefreshesOnlyVisibleNewAndReplacedEntries(t *testing.T) {
	root := t.TempDir()
	for _, namespace := range []string{"sessions", "archived_sessions"} {
		if err := os.MkdirAll(filepath.Join(root, namespace), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	baseline, err := scanNativeNamespace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "sessions", "2099", "12", "31")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(directory, "external.jsonl")
	if err := os.WriteFile(target, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "._external.jsonl"), []byte("sidecar"), 0o600); err != nil {
		t.Fatal(err)
	}
	hiddenDirectory := filepath.Join(directory, ".hidden")
	if err := os.MkdirAll(hiddenDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hiddenDirectory, "ignored.jsonl"), []byte("hidden"), 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := scanNativeNamespace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []nativeNamespaceRefreshEntry{
		{route: "/sessions/2099", directory: true},
		{route: "/sessions/2099/12", directory: true},
		{route: "/sessions/2099/12/31", directory: true},
		{route: "/sessions/2099/12/31/external.jsonl", directory: false},
	}
	if got := nativeNamespaceRefreshDelta(baseline, current); !slices.Equal(got, want) {
		t.Fatalf("new namespace refresh entries = %#v, want %#v", got, want)
	}

	if err := os.WriteFile(target, []byte("same-inode-update\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	modified, err := scanNativeNamespace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = []nativeNamespaceRefreshEntry{{route: "/sessions/2099/12/31/external.jsonl", directory: false}}
	if got := nativeNamespaceRefreshDelta(current, modified); !slices.Equal(got, want) {
		t.Fatalf("same-inode data refresh entries = %#v, want %#v", got, want)
	}

	oldTarget := filepath.Join(root, "old-external.jsonl")
	if err := os.Rename(target, oldTarget); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("replacement\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	replaced, err := scanNativeNamespace(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = []nativeNamespaceRefreshEntry{{route: "/sessions/2099/12/31/external.jsonl", directory: false}}
	if got := nativeNamespaceRefreshDelta(modified, replaced); !slices.Equal(got, want) {
		t.Fatalf("replacement namespace refresh entries = %#v, want %#v", got, want)
	}
}

func TestWatchNativeNamespaceBumpsVersionForExternalEntryChanges(t *testing.T) {
	root := t.TempDir()
	for _, namespace := range []string{"sessions", "archived_sessions"} {
		if err := os.MkdirAll(filepath.Join(root, namespace), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- filesystem.WatchNativeNamespace(ctx) }()
	initial := filesystem.NamespaceVersion()
	readyDeadline := time.Now().Add(5 * time.Second)
	for filesystem.NamespaceVersion() == initial && time.Now().Before(readyDeadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if filesystem.NamespaceVersion() == initial {
		t.Fatal("native namespace watcher did not become ready")
	}
	baseline := filesystem.NamespaceVersion()
	sessionsBefore, errno := filesystem.Getattr("/sessions")
	if errno != 0 {
		t.Fatalf("sessions Getattr before change errno=%v", errno)
	}
	archivedBefore, errno := filesystem.Getattr("/archived_sessions")
	if errno != 0 {
		t.Fatalf("archived Getattr before change errno=%v", errno)
	}
	target := filepath.Join(root, "sessions", "external.jsonl")
	if err := os.WriteFile(target, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for filesystem.NamespaceVersion() == baseline && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if filesystem.NamespaceVersion() == baseline {
		t.Fatal("external namespace creation did not bump the version")
	}
	sessionsAfter, errno := filesystem.Getattr("/sessions")
	if errno != 0 {
		t.Fatalf("sessions Getattr after change errno=%v", errno)
	}
	if sessionsAfter.ObjectID != sessionsBefore.ObjectID {
		t.Fatalf("changed directory replaced stable object ID %q with %q", sessionsBefore.ObjectID, sessionsAfter.ObjectID)
	}
	if sessionsAfter.DirectoryGeneration <= sessionsBefore.DirectoryGeneration {
		t.Fatalf("changed directory generation did not advance: before=%d after=%d", sessionsBefore.DirectoryGeneration, sessionsAfter.DirectoryGeneration)
	}
	archivedAfter, errno := filesystem.Getattr("/archived_sessions")
	if errno != 0 {
		t.Fatalf("archived Getattr after change errno=%v", errno)
	}
	if archivedAfter.ObjectID != archivedBefore.ObjectID {
		t.Fatalf("unrelated directory identity changed from %q to %q", archivedBefore.ObjectID, archivedAfter.ObjectID)
	}

	baseline = filesystem.NamespaceVersion()
	file, err := os.OpenFile(target, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("{\"updated\":true}\n")); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for filesystem.NamespaceVersion() == baseline && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if filesystem.NamespaceVersion() == baseline {
		t.Fatal("same-inode external append did not bump the version")
	}
	attribute, errno := filesystem.Getattr("/sessions/external.jsonl")
	if errno != 0 || attribute.Size != int64(len("{}\n{\"updated\":true}\n")) {
		t.Fatalf("same-inode external append size=%d errno=%v", attribute.Size, errno)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("native namespace watcher did not stop")
	}
}

func TestWatchNativeNamespaceStartsWithMissingNamespaceDirectories(t *testing.T) {
	root := t.TempDir()
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	initial := filesystem.NamespaceVersion()
	go func() { done <- filesystem.WatchNativeNamespace(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for filesystem.NamespaceVersion() == initial && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if filesystem.NamespaceVersion() == initial {
		t.Fatal("native namespace watcher did not become ready")
	}
	for _, name := range []string{"sessions", "archived_sessions"} {
		if info, err := os.Stat(filepath.Join(root, name)); err != nil || !info.IsDir() {
			t.Fatalf("native %s directory is unavailable: %v", name, err)
		}
	}
	before := filesystem.NamespaceVersion()
	if err := os.WriteFile(filepath.Join(root, "sessions", "new.jsonl"), []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for filesystem.NamespaceVersion() == before && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if filesystem.NamespaceVersion() == before {
		t.Fatal("first native file creation was not watched")
	}
}

func TestWatchNativeNamespaceRearmsAfterNamespaceActivation(t *testing.T) {
	root := t.TempDir()
	home := t.TempDir()
	for _, name := range []string{"sessions", "archived_sessions"} {
		if err := os.Mkdir(filepath.Join(home, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	initial := filesystem.NamespaceVersion()
	go func() { done <- filesystem.WatchNativeNamespace(ctx) }()
	defer func() {
		cancel()
		if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	}()
	waitAdvance := func(before uint64) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for filesystem.NamespaceVersion() <= before && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if filesystem.NamespaceVersion() <= before {
			t.Fatal("native namespace activation was not watched")
		}
	}
	waitAdvance(initial)
	for _, name := range []string{"sessions", "archived_sessions"} {
		if err := os.Remove(filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(home, name), filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	before := filesystem.NamespaceVersion()
	target := filepath.Join(root, "sessions", "activated.jsonl")
	if err := os.WriteFile(target, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitAdvance(before)
	// The first content-only append must also be seen after the directory inode
	// has been replaced, not just the earlier root rename event.
	time.Sleep(100 * time.Millisecond)
	before = filesystem.NamespaceVersion()
	file, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := file.WriteString("append\n")
	if err := errors.Join(writeErr, file.Close()); err != nil {
		t.Fatal(err)
	}
	waitAdvance(before)
}

func TestWatchNativeNamespaceContinuesAfterSamePathReplacement(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "sessions", "replace.jsonl")
	if err := os.WriteFile(target, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	initial := filesystem.NamespaceVersion()
	go func() { done <- filesystem.WatchNativeNamespace(ctx) }()
	defer func() { cancel(); <-done }()
	waitChange := func(before uint64) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if filesystem.NamespaceVersion() > before {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("replacement inode is no longer watched")
	}
	waitChange(initial)
	before := filesystem.NamespaceVersion()
	replacement := filepath.Join(root, "sessions", ".replacement")
	if err := os.WriteFile(replacement, []byte("replacement\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, target); err != nil {
		t.Fatal(err)
	}
	waitChange(before)
	// Let the rename/create batch drain before testing content-only events.
	for round := 0; round < 2; round++ {
		time.Sleep(100 * time.Millisecond)
		before = filesystem.NamespaceVersion()
		file, err := os.OpenFile(target, os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := file.WriteString("new content\n")
		closeErr := file.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			t.Fatal(err)
		}
		waitChange(before)
	}
}

// watchedNativeRoot runs the watcher on an empty native root.
func watchedNativeRoot(t *testing.T, refresh func(routes []string) error) (day string, stop func() error) {
	t.Helper()
	root := t.TempDir()
	day = filepath.Join(root, "sessions", "2099")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(root)
	filesystem.SetNameRefresher(refresh)
	version := filesystem.NamespaceVersion()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- filesystem.WatchNativeNamespace(ctx) }()
	stop = func() error {
		cancel()
		select {
		case err := <-done:
			return err
		case <-time.After(3 * time.Second):
			return errors.New("the watcher does not stop")
		}
	}
	for deadline := time.Now().Add(3 * time.Second); filesystem.NamespaceVersion() == version; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the watcher does not start")
		}
	}
	return day, stop
}

func TestNewNamesAreRefreshedUntilThatWorks(t *testing.T) {
	previous := nativeNamespaceRefreshRetry
	nativeNamespaceRefreshRetry = 10 * time.Millisecond
	defer func() { nativeNamespaceRefreshRetry = previous }()
	asked := make(chan []string, 16)
	failures := 1
	day, stop := watchedNativeRoot(t, func(routes []string) error {
		asked <- routes
		if failures--; failures >= 0 {
			return errors.New("mount is temporarily unavailable")
		}
		return nil
	})
	if err := os.WriteFile(filepath.Join(day, "new.jsonl"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for attempt := range 2 {
		select {
		case routes := <-asked:
			if !slices.Contains(routes, "/sessions/2099/new.jsonl") {
				t.Fatalf("attempt %d refreshed %q", attempt, routes)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("attempt %d did not come", attempt)
		}
	}
	time.Sleep(700 * time.Millisecond)
	if len(asked) != 0 {
		t.Fatalf("a refreshed name was refreshed again: %q", <-asked)
	}
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestServiceStopsWhileTheMountDoesNotAnswer(t *testing.T) {
	asked, answer := make(chan struct{}, 1), make(chan struct{})
	defer close(answer)
	day, stop := watchedNativeRoot(t, func([]string) error {
		asked <- struct{}{}
		<-answer
		return nil
	})
	if err := os.WriteFile(filepath.Join(day, "new.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	<-asked
	if err := stop(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

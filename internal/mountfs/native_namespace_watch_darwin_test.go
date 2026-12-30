//go:build darwin

package mountfs

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// watchedFiles is a native root with a day in it, and the files of the watcher.
func watchedFiles(t *testing.T) (*nativeNamespaceFiles, string) {
	t.Helper()
	root := t.TempDir()
	day := filepath.Join(root, "sessions", "2099", "12", "30")
	for _, folder := range []string{day, filepath.Join(root, "archived_sessions")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	files, err := openNativeNamespaceFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(files.close)
	return files, day
}

// takeAll works through everything that has happened and returns what is new
// or different.
func takeAll(t *testing.T, files *nativeNamespaceFiles, internal func(string) bool) []string {
	t.Helper()
	if internal == nil {
		internal = func(string) bool { return false }
	}
	found := make(map[string]bool)
	events := make([]unix.Kevent_t, 8)
	for {
		timeout := unix.NsecToTimespec((5 * time.Millisecond).Nanoseconds())
		count, err := unix.Kevent(files.queue, nil, events, &timeout)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if count == 0 {
			return slices.Sorted(maps.Keys(found))
		}
		_, changed, err := files.take(events[:count], internal)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range changed {
			found[entry.route] = true
		}
	}
}

func write(t *testing.T, name, content string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyVisibleNewAndReplacedNamesAreRefreshed(t *testing.T) {
	files, day := watchedFiles(t)
	next := filepath.Join(filepath.Dir(day), "31")
	if err := os.MkdirAll(filepath.Join(next, ".hidden"), 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(next, "external.jsonl")
	write(t, target, "one\n")
	write(t, filepath.Join(next, "._external.jsonl"), "sidecar")
	write(t, filepath.Join(next, ".hidden", "ignored.jsonl"), "hidden")
	const route = "/sessions/2099/12/31/external.jsonl"
	if got, want := takeAll(t, files, nil), []string{"/sessions/2099/12/31", route}; !slices.Equal(got, want) {
		t.Fatalf("new names = %q, want %q", got, want)
	}

	write(t, target, "same-inode-update\n")
	if got, want := takeAll(t, files, nil), []string{route}; !slices.Equal(got, want) {
		t.Fatalf("same file with other content = %q, want %q", got, want)
	}

	if err := os.Rename(target, filepath.Join(filepath.Dir(files.root), "old-external.jsonl")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(filepath.Join(filepath.Dir(files.root), "old-external.jsonl")) })
	write(t, target, "replacement\n")
	if got, want := takeAll(t, files, nil), []string{route}; !slices.Equal(got, want) {
		t.Fatalf("replaced file = %q, want %q", got, want)
	}

	own := func(name string) bool { return name == target }
	write(t, target, "written by the service\n")
	if got := takeAll(t, files, own); len(got) != 0 {
		t.Fatalf("what the service wrote itself = %q, want nothing", got)
	}
}

// With thousands of sessions, looking at all of them for every new file costs
// more than anything else the service does.
func TestOnlyTheFolderThatChangedIsRead(t *testing.T) {
	files, day := watchedFiles(t)
	other := filepath.Join(filepath.Dir(day), "31")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	takeAll(t, files, nil)
	// Nobody has seen the event of the second file yet.
	write(t, filepath.Join(day, "one.jsonl"), "one\n")
	write(t, filepath.Join(other, "two.jsonl"), "two\n")
	changed, err := files.read(day)
	if err != nil {
		t.Fatal(err)
	}
	if len(changed) != 1 || changed[0].route != "/sessions/2099/12/30/one.jsonl" {
		t.Fatalf("read of one folder = %v", changed)
	}
	if err := os.Remove(filepath.Join(day, "one.jsonl")); err != nil {
		t.Fatal(err)
	}
	if changed, err = files.read(day); err != nil || len(changed) != 0 || files.byPath[filepath.Join(day, "one.jsonl")] != nil {
		t.Fatalf("read after the file is gone = %v, %v", changed, err)
	}
	if changed, err = files.read(filepath.Dir(day)); err != nil || len(changed) != 0 {
		t.Fatalf("read of the folder above = %v, %v", changed, err)
	}
	if got := takeAll(t, files, nil); !slices.Contains(got, "/sessions/2099/12/31/two.jsonl") {
		t.Fatalf("the event of the second file = %q", got)
	}
}

// After any changes the watcher knows exactly what somebody who looks at
// everything finds, and has one watch for each.
func TestWatcherKnowsWhatIsThere(t *testing.T) {
	files, _ := watchedFiles(t)
	outside := t.TempDir()
	rng := rand.New(rand.NewPCG(1, 2))
	place := func() string {
		namespace := []string{"sessions", "archived_sessions"}[rng.IntN(2)]
		return filepath.Join(files.root, namespace, []string{"a", "b"}[rng.IntN(2)], []string{"c", "d", "e"}[rng.IntN(3)])
	}
	for round := range 300 {
		for range 1 + rng.IntN(12) {
			from, to := place(), place()
			name := fmt.Sprintf("%d.jsonl", rng.IntN(4))
			// Many of these fail, as whatever they need is not there.
			switch rng.IntN(10) {
			case 0, 1:
				_ = os.MkdirAll(from, 0o700)
			case 2, 3:
				_ = os.WriteFile(filepath.Join(from, name), fmt.Appendf(nil, "%d", rng.Uint64()), 0o600)
			case 4:
				_ = os.Remove(filepath.Join(from, name))
			case 5:
				_ = os.Rename(filepath.Join(from, name), filepath.Join(to, name))
			case 6:
				_ = os.Rename(from, to)
			case 7:
				_ = os.Rename(filepath.Dir(from), filepath.Dir(to))
			case 8:
				_ = os.Link(filepath.Join(from, name), filepath.Join(to, name))
			case 9:
				if rng.IntN(3) == 0 {
					_ = os.Rename(filepath.Dir(from), filepath.Join(outside, fmt.Sprint(rng.Uint64())))
				} else {
					_ = os.RemoveAll(from)
				}
			}
		}
		takeAll(t, files, nil)
		fresh, err := openNativeNamespaceFiles(files.root)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := knownFiles(files), knownFiles(fresh); !maps.Equal(got, want) {
			t.Fatalf("round %d: the watcher knows\n%v\nbut there is\n%v", round, got, want)
		}
		if len(files.byDescriptor) != len(files.byPath) {
			t.Fatalf("round %d: %d watches for %d names", round, len(files.byDescriptor), len(files.byPath))
		}
		fresh.close()
	}
}

func knownFiles(files *nativeNamespaceFiles) map[string]string {
	known := make(map[string]string)
	for name, file := range files.byPath {
		known[name] = fmt.Sprintf("%s %+v %v", file.objectID, file.entry, slices.Sorted(maps.Keys(file.names)))
	}
	return known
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

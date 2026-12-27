package cli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

// madeUpRecords is that many bytes, or a little more, of lines that do not
// compress to nothing.
func madeUpRecords(seed uint64, size int) []byte {
	source := rand.NewChaCha8([32]byte{byte(seed)})
	var out bytes.Buffer
	noise := make([]byte, 96)
	for line := 0; out.Len() < size; line++ {
		_, _ = source.Read(noise)
		fmt.Fprintf(&out, "{\"line\":%d,\"seed\":%d,\"text\":%q}\n", line, seed, hex.EncodeToString(noise))
	}
	return out.Bytes()
}

type foldedFile struct {
	t          *testing.T
	filesystem *mountfs.Filesystem
	home       string
	store      string
	route      string
	content    []byte
}

// newFoldedFile is one file that was folded for good: packed, and its original
// removed.
func newFoldedFile(t *testing.T, size int) *foldedFile {
	t.Helper()
	needsMount(t)
	content := madeUpRecords(1, size)
	filesystem, home, store, route, native := daemonEnrollmentFixture(t, content)
	id := writeEnrollmentRequestForTest(t, store, route, native)
	if err := processEnrollmentRequests(context.Background(), filesystem, home, store); err != nil {
		t.Fatal(err)
	}
	if result := readEnrollmentResultForTest(t, store, id); !result.Committed {
		t.Fatalf("first fold = %+v", result)
	}
	file := &foldedFile{t: t, filesystem: filesystem, home: home, store: store, route: route, content: content}
	file.finish()
	return file
}

func (f *foldedFile) run(args ...string) {
	f.t.Helper()
	root := NewRootCommand()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&output)
	root.SetArgs(append(args, "--codex-home", f.home, "--store", f.store))
	if err := root.ExecuteContext(context.Background()); err != nil {
		f.t.Fatalf("%v: %v\n%s", args, err, output.String())
	}
}

// finish does what the rest of a cycle does after a file was folded, and what
// the daemon does when it notices.
func (f *foldedFile) finish() {
	f.t.Helper()
	f.run("pack", "build")
	f.run("fs", "retire-native", f.id(), "--apply")
	f.run("pack", "retire-loose", "--apply")
	f.reload()
}

func (f *foldedFile) reload() {
	f.t.Helper()
	state, err := managedState(f.store, f.id())
	if err != nil {
		f.t.Fatal(err)
	}
	session, resolver, err := openManagedNamespaceSession(context.Background(), f.store, state)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.filesystem.UpsertSessionAtOwned(f.id(), f.route, session, resolver); err != nil {
		f.t.Fatal(err)
	}
	if err := writeMountAcknowledgement(f.store, f.id(), state.Generation, f.route); err != nil {
		f.t.Fatal(err)
	}
}

func (f *foldedFile) id() string {
	f.t.Helper()
	routes, err := mountfs.ManagedNamespaceRoutes(f.store)
	if err != nil {
		f.t.Fatal(err)
	}
	for id, route := range routes {
		if route == f.route {
			return id
		}
	}
	f.t.Fatalf("nothing is folded at %s: %v", f.route, routes)
	return ""
}

func (f *foldedFile) state() vfs.SessionState {
	f.t.Helper()
	state, err := managedState(f.store, f.id())
	if err != nil {
		f.t.Fatal(err)
	}
	return state
}

// write puts data into the file the way a program does.
func (f *foldedFile) write(data []byte, offset int) {
	f.t.Helper()
	handle, errno := f.filesystem.Open(f.route, os.O_RDWR)
	if errno != 0 {
		f.t.Fatalf("open for writing: %v", errno)
	}
	if n, errno := f.filesystem.Write(handle, data, int64(offset)); errno != 0 || n != len(data) {
		f.t.Fatalf("write %d of %d: %v", n, len(data), errno)
	}
	if errno := f.filesystem.Release(handle); errno != 0 {
		f.t.Fatal(errno)
	}
	content := append([]byte(nil), f.content...)
	if missing := offset + len(data) - len(content); missing > 0 {
		content = append(content, make([]byte, missing)...)
	}
	copy(content[offset:], data)
	f.content = content
}

func (f *foldedFile) check() {
	f.t.Helper()
	if got := readMountedForTest(f.t, f.filesystem, f.route); !bytes.Equal(got, f.content) {
		f.t.Fatalf("the file reads back %d bytes, want %d, or differs in them", len(got), len(f.content))
	}
}

// foldAgain asks the daemon for it and returns the new id and the answer.
func (f *foldedFile) foldAgain() (string, enrollmentResult) {
	f.t.Helper()
	written, err := writtenSinceFolded(context.Background(), f.store)
	if err != nil || len(written) != 1 || written[0].Route != f.route || !written[0].Again {
		f.t.Fatalf("files worth folding again = %+v, %v", written, err)
	}
	return f.submit(written[0].Identity)
}

func (f *foldedFile) submit(observed mountfs.NativeIdentity) (string, enrollmentResult) {
	f.t.Helper()
	id, err := newEnrollmentID()
	if err != nil {
		f.t.Fatal(err)
	}
	request := enrollmentRequest{ID: id, Route: f.route, Observed: observed}
	if err := writeJSONAtomically(filepath.Join(enrollmentRequestDirectory(f.store), id+".json"), request); err != nil {
		f.t.Fatal(err)
	}
	if err := processEnrollmentRequests(context.Background(), f.filesystem, f.home, f.store); err != nil {
		f.t.Fatal(err)
	}
	return id, readEnrollmentResultForTest(f.t, f.store, id)
}

// checkNothingLeft makes sure that an attempt that was given up left no trace.
func (f *foldedFile) checkNothingLeft(id string) {
	f.t.Helper()
	for _, path := range []string{
		filepath.Join(f.store, "fs", "sessions", id), filepath.Join(f.store, "fs", "snapshots", id), fold.ManifestPath(f.store, id),
	} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			f.t.Errorf("%s was left behind: %v", path, err)
		}
	}
	if _, named := f.filesystem.ManagedNamespaceSnapshot().Routes[id]; named {
		f.t.Errorf("the reservation %s was left behind", id)
	}
}

func TestFoldAgainStoresWhatWasWrittenAndKeepsEverythingElse(t *testing.T) {
	for name, write := range map[string]func(*foldedFile){
		"rewritten": func(f *foldedFile) { f.write([]byte("{\"line\":0,\"changed\":true}"), 0) },
		"added to":  func(f *foldedFile) { f.write(madeUpRecords(2, 1<<20), len(f.content)) },
		"added to and rewritten": func(f *foldedFile) {
			f.write(madeUpRecords(2, 1<<20), len(f.content))
			f.write([]byte("changed"), len(f.content)-100)
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFoldedFile(t, 2<<20)
			write(f)
			modified := time.Now().Add(-3 * time.Hour).Truncate(time.Microsecond)
			if errno := f.filesystem.SetAttributes(f.route, mountfs.SetAttrRequest{
				Valid: fskitproto.SetAttrMode | fskitproto.SetAttrModifyTime, Mode: 0o640, ModTime: modified,
			}); errno != 0 {
				t.Fatal(errno)
			}
			old, before := f.state(), f.attributes()

			id, answer := f.foldAgain()
			if !answer.Committed {
				t.Fatalf("answer = %+v", answer)
			}
			if f.id() != id {
				t.Fatalf("the file is served as %s, want %s", f.id(), id)
			}
			f.check()
			if after := f.attributes(); after.Mode != before.Mode || after.Size != before.Size || !after.ModTime.Equal(before.ModTime) || !after.ModTime.Equal(modified) {
				t.Fatalf("attributes before %+v, after %+v", before, after)
			}
			if state := f.state(); state.BackingPath != "" || state.BaseBytes != int64(len(f.content)) {
				t.Fatalf("not all of it is folded: %+v", state)
			}
			if manifest, err := fold.LoadManifest(f.store, id); err != nil || manifest.Session.RolloutPath != homeRolloutPath(f.home, f.route) || !manifest.Session.Archived {
				t.Fatalf("source = %+v, %v", manifest.Session, err)
			}

			// The old copy goes; the new content has two places until it is packed.
			f.removeOld(old)
			f.check()
			f.finish()
			f.check()
			if again, err := writtenSinceFolded(context.Background(), f.store); err != nil || len(again) != 0 {
				t.Fatalf("it is folded a third time: %+v, %v", again, err)
			}

			// It stays an ordinary folded file: it takes writes, and folds again.
			f.write(madeUpRecords(3, 1<<20), len(f.content))
			f.check()
			old = f.state()
			if _, answer := f.foldAgain(); !answer.Committed {
				t.Fatalf("answer to the next time = %+v", answer)
			}
			f.removeOld(old)
			f.finish()
			f.check()
			f.run("doctor")
			f.run("pack", "doctor")
		})
	}
}

func (f *foldedFile) attributes() mountfs.Attr {
	f.t.Helper()
	attributes, errno := f.filesystem.Getattr(f.route)
	if errno != 0 {
		f.t.Fatal(errno)
	}
	return attributes
}

// removeOld lets the daemon remove what the file was before.
func (f *foldedFile) removeOld(old vfs.SessionState) {
	f.t.Helper()
	if err := f.filesystem.RetireReplacedFiles(context.Background()); err != nil {
		f.t.Fatal(err)
	}
	deletion, err := vfs.LoadSessionDeletion(f.store, old.SessionID)
	if err != nil {
		f.t.Fatal(err)
	}
	if deletion.Route == f.route {
		f.t.Fatal("the deletion of the old copy claims the name of the file")
	}
	if err := f.filesystem.HideDeletedSessionAt(deletion.SessionID, deletion.Route); err != nil {
		f.t.Fatal(err)
	}
	if purged, err := vfs.AdvanceSessionDeletion(f.store, deletion); err != nil || !purged {
		f.t.Fatalf("purged=%t %v", purged, err)
	}
	if err := f.filesystem.ForgetManagedName(old.SessionID); err != nil {
		f.t.Fatal(err)
	}
	kept, err := storage.Scan(context.Background(), storage.Options{StoreDir: f.store})
	if err != nil {
		f.t.Fatal(err)
	}
	if kept.WritableBackings.Files != 0 {
		f.t.Errorf("%d whole copies are still there", kept.WritableBackings.Files)
	}
	_ = filepath.WalkDir(filepath.Join(f.store, "fs"), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.Contains(path, old.SessionID) {
			return err
		}
		if info, err := entry.Info(); err != nil || info.Size() > 32<<10 {
			f.t.Errorf("%s is still there (%v)", path, err)
		}
		return nil
	})
	if _, err := os.Lstat(old.ManifestPath); !errors.Is(err, os.ErrNotExist) {
		f.t.Errorf("the old manifest is still there: %v", err)
	}
}

// A file that was folded again must come back as an ordinary one like any
// other, although the store remembers for good that its old copy was deleted.
func TestAFileFoldedAgainIsSeenAfterItIsUnfolded(t *testing.T) {
	f := newFoldedFile(t, 1<<20)
	f.write([]byte("x"), 10)
	old := f.state()
	id, answer := f.foldAgain()
	if !answer.Committed {
		t.Fatalf("answer = %+v", answer)
	}
	f.removeOld(old)
	native := filepath.Join(f.home, "fold-native", filepath.FromSlash(f.route[1:]))
	if err := os.WriteFile(native, f.content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.filesystem.RemoveSession(id); err != nil {
		t.Fatal(err)
	}
	if err := f.filesystem.ForgetManagedName(id); err != nil {
		t.Fatal(err)
	}
	f.check()
}

func TestFoldAgainGivesWay(t *testing.T) {
	refused := func(t *testing.T, f *foldedFile, want string) {
		t.Helper()
		old := f.id()
		id, answer := f.foldAgain()
		if answer.Committed || !answer.Rejected || !strings.Contains(answer.Error, want) {
			t.Fatalf("answer = %+v, want it refused because %s", answer, want)
		}
		if f.id() != old {
			t.Fatalf("the file moved from %s to %s", old, f.id())
		}
		f.checkNothingLeft(id)
		f.check()
	}
	duringFold := func(t *testing.T, act func()) {
		t.Helper()
		run := runEnrollmentCommand
		t.Cleanup(func() { runEnrollmentCommand = run })
		runEnrollmentCommand = func(ctx context.Context, args []string) error {
			err := run(ctx, args)
			if args[0] == "fold" {
				act()
			}
			return err
		}
	}
	rewritten := func(t *testing.T) *foldedFile {
		f := newFoldedFile(t, 1<<20)
		f.write([]byte("x"), 10)
		return f
	}
	open := func(t *testing.T, f *foldedFile, flags int) {
		t.Helper()
		handle, errno := f.filesystem.Open(f.route, flags)
		if errno != 0 {
			t.Fatal(errno)
		}
		t.Cleanup(func() { f.filesystem.Release(handle) })
	}

	t.Run("to a reader", func(t *testing.T) {
		f := rewritten(t)
		open(t, f, os.O_RDONLY)
		refused(t, f, "the file is open")
	})
	t.Run("to a program that opens the file meanwhile", func(t *testing.T) {
		f := rewritten(t)
		duringFold(t, func() { open(t, f, os.O_RDWR) })
		refused(t, f, "the file is open")
	})
	t.Run("to a write meanwhile", func(t *testing.T) {
		f := rewritten(t)
		duringFold(t, func() { f.write([]byte("more\n"), len(f.content)) })
		refused(t, f, "changed while it was folded")
	})
	t.Run("to an addition meanwhile", func(t *testing.T) {
		f := newFoldedFile(t, 1<<20)
		f.write(madeUpRecords(2, 1<<20), len(f.content))
		duringFold(t, func() { f.write([]byte("more\n"), len(f.content)) })
		refused(t, f, "changed while it was folded")
	})
	t.Run("to a restore of everything", func(t *testing.T) {
		f := rewritten(t)
		f.filesystem.SetFoldPaused(func() bool { return true })
		refused(t, f, "restore-all")
	})
	t.Run("to the file being unfolded", func(t *testing.T) {
		f := rewritten(t)
		target := vfs.NativeFile{Bytes: int64(len(f.content)), SHA256: strings.Repeat("0", 64)}
		if _, err := createRetirementRequest(f.store, f.id(), f.state().Generation, f.route, target); err != nil {
			t.Fatal(err)
		}
		id, answer := f.foldAgain()
		if answer.Committed || !strings.Contains(answer.Error, "being turned back") {
			t.Fatalf("answer = %+v", answer)
		}
		f.checkNothingLeft(id)
		f.check()
	})
}

// A write that leaves the size as it is and then puts the old modification time
// back is a write all the same.
func TestFoldAgainNoticesAWriteThatHidesItself(t *testing.T) {
	f := newFoldedFile(t, 1<<20)
	f.write([]byte("x"), 10)
	backing := f.state().BackingPath
	before, err := os.Lstat(backing)
	if err != nil {
		t.Fatal(err)
	}
	id, err := newEnrollmentID()
	if err != nil {
		t.Fatal(err)
	}
	err = f.filesystem.FoldAgain(context.Background(), id, f.route, mountfs.NativeFileIdentity(before), mountfs.FoldAgainOptions{
		Prepare: func(ctx context.Context, current *vfs.Session, id string) (*vfs.Session, io.Closer, error) {
			return prepareFoldAgain(ctx, f.home, f.store, f.route, current, id)
		},
		Discard: func(id string) error { return discardEnrollmentArtifacts(f.store, id) },
		// This is asked after the content was compared.
		ExternalWriter: func(string) (bool, error) {
			f.write([]byte("y"), 10)
			return false, os.Chtimes(backing, before.ModTime(), before.ModTime())
		},
	})
	if !errors.Is(err, mountfs.ErrEnrollmentRejected) {
		t.Fatalf("a hidden write was not noticed: %v", err)
	}
	f.checkNothingLeft(id)
	f.check()
}

// Whatever a daemon had prepared when it was stopped goes at the next start, and
// the file is served as before.
func TestFoldAgainThatWasCutShortLeavesNothing(t *testing.T) {
	f := newFoldedFile(t, 1<<20)
	f.write([]byte("x"), 10)
	backing, old := f.state().BackingPath, f.id()
	info, err := os.Lstat(backing)
	if err != nil {
		t.Fatal(err)
	}
	id, err := newEnrollmentID()
	if err != nil {
		t.Fatal(err)
	}
	cutShort := errors.New("cut short")
	err = f.filesystem.FoldAgain(context.Background(), id, f.route, mountfs.NativeFileIdentity(info), mountfs.FoldAgainOptions{
		Prepare: func(ctx context.Context, current *vfs.Session, id string) (*vfs.Session, io.Closer, error) {
			session, closer, err := prepareFoldAgain(ctx, f.home, f.store, f.route, current, id)
			return session, closer, errors.Join(err, cutShort)
		},
		Discard: func(string) error { return cutShort },
	})
	if !errors.Is(err, cutShort) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(f.store, "fs", "sessions", id, "state.json")); err != nil {
		t.Fatalf("nothing was prepared: %v", err)
	}

	next := mountfs.NewCanonical()
	next.SetNativeRoot(filepath.Join(f.home, "fold-native"))
	if err := next.SetManagedStore(f.store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.CloseSessions() })
	if err := cleanupStaleEnrollments(next, f.store); err != nil {
		t.Fatal(err)
	}
	f.filesystem = next
	f.checkNothingLeft(id)
	if f.id() != old {
		t.Fatalf("the file is %s now, was %s", f.id(), old)
	}
	if aside, err := os.ReadDir(filepath.Join(f.store, "fs", "retired")); err == nil && len(aside) != 0 {
		t.Fatalf("%d leftovers were kept", len(aside))
	}
	f.reload()
	f.check()
}

// A full disk can also keep an attempt from being cleared away. That must not
// keep the file from being folded once there is room again.
func TestFoldAgainAfterAnAttemptThatCouldNotBeClearedAway(t *testing.T) {
	f := newFoldedFile(t, 3<<20)
	f.write(madeUpRecords(2, 2<<20), 100)
	run := runEnrollmentCommand
	t.Cleanup(func() { runEnrollmentCommand = run })
	names := filepath.Join(f.store, "fs", "namespace.json")
	// Nothing can be renamed over a folder with something in it.
	runEnrollmentCommand = func(ctx context.Context, args []string) error {
		if err := errors.Join(os.Rename(names, names+".kept"), os.MkdirAll(filepath.Join(names, "full"), 0o700)); err != nil {
			t.Error(err)
		}
		return errors.New("no space left on device")
	}
	old := f.id()
	given, answer := f.foldAgain()
	if answer.Committed {
		t.Fatalf("answer = %+v", answer)
	}
	if err := f.filesystem.RetireReplacedFiles(t.Context()); err == nil {
		t.Fatal("clearing it away worked although nothing can be written")
	}
	if err := errors.Join(os.RemoveAll(names), os.Rename(names+".kept", names)); err != nil {
		t.Fatal(err)
	}
	runEnrollmentCommand = run
	if f.id() != old {
		t.Fatalf("the file moved from %s to %s", old, f.id())
	}
	if err := f.filesystem.RetireReplacedFiles(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.checkNothingLeft(given)
	if excluded, err := mountfs.EnrollmentExcludedRoutes(f.store); err != nil || len(excluded) != 1 {
		t.Fatalf("reserved routes = %v, %v", excluded, err)
	}
	f.check()
	id, answer := f.foldAgain()
	if !answer.Committed || f.id() != id {
		t.Fatalf("answer = %+v", answer)
	}
	f.check()
}

func TestOnlyFilesWithMuchNewContentAreFoldedAgain(t *testing.T) {
	f := newFoldedFile(t, 24<<20)
	want := func(count int, why string) {
		t.Helper()
		if written, err := writtenSinceFolded(context.Background(), f.store); err != nil || len(written) != count {
			t.Fatalf("%s: %d file(s), want %d (%v)", why, len(written), count, err)
		}
	}
	want(0, "nothing was written")
	f.write(madeUpRecords(2, 1<<20), len(f.content))
	want(0, "a megabyte is little for this file")
	f.write(madeUpRecords(3, 1<<20), len(f.content))
	want(1, "a sixteenth of the file is new")
	if err := writeJSONAtomically(filepath.Join(f.store, storage.PolicyFilename), map[string]any{
		"version": 1, "limits": storage.DefaultLimits,
		"retention": storage.RetentionPolicy{NativeSnapshots: storage.NativeSnapshotRetentionManual},
	}); err != nil {
		t.Fatal(err)
	}
	want(0, "every original is kept")
}

// The same cycle that folds new files does it, after the same idle time, and
// neither counts the file as a new one nor as one that still waits.
func TestCycleFoldsAgainWhatWasWritten(t *testing.T) {
	f := newFoldedFile(t, 1<<20)
	f.write([]byte("x"), 10)
	old := f.state()
	allowEnrollmentWriterProbe(t)
	allowEnrollmentNamespaceReadiness(t)
	previousProbe, previousSubmit, previousRun := mountHealthProbe, enrollNativeCandidate, runEnrollmentCommand
	t.Cleanup(func() {
		mountHealthProbe, enrollNativeCandidate, runEnrollmentCommand = previousProbe, previousSubmit, previousRun
	})
	mountHealthProbe = func(string) error { return nil }
	enrollNativeCandidate = func(_ context.Context, _ string, request enrollmentRequest) (enrollmentResult, error) {
		_, answer := f.submit(request.Observed)
		return answer, nil
	}
	runEnrollmentCommand = func(_ context.Context, args []string) error {
		root := NewRootCommand()
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		return root.Execute()
	}
	// There is no mount here, so the file stands where the mount would show it.
	visible := homeRolloutPath(f.home, f.route)
	if err := os.MkdirAll(filepath.Dir(visible), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(visible, f.content, 0o600); err != nil {
		t.Fatal(err)
	}
	flags := nativeEnrollmentFlags(f.home, f.store, filepath.Join(f.home, "fold-native"), 0)
	flags.canary, flags.stableFor = true, time.Hour
	cycle := func() FSEnrollmentApplyResult {
		t.Helper()
		result, err := runEnrollmentCycle(context.Background(), flags)
		if err != nil {
			t.Fatal(err)
		}
		if waiting := enrollmentRemainingWaiting(result); waiting != 0 {
			t.Fatalf("%d files are said to wait for folding", waiting)
		}
		if folded := enrollmentManagedCount(context.Background(), flags); folded != 1 {
			t.Fatalf("%d files are said to be folded, want 1", folded)
		}
		return result
	}

	if result := cycle(); result.Apply.Applied != 0 || f.id() != old.SessionID {
		t.Fatalf("a file that was just written to was folded again: %+v", result.Apply)
	}
	idle := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(visible, idle, idle); err != nil {
		t.Fatal(err)
	}
	cycle()
	observations, err := enroll.LoadObservations(enrollmentObservationPath(f.store))
	if err != nil {
		t.Fatal(err)
	}
	for key, seen := range observations {
		seen.StableSinceUnixNano = idle.UnixNano()
		observations[key] = seen
	}
	if err := enroll.SaveObservations(enrollmentObservationPath(f.store), observations); err != nil {
		t.Fatal(err)
	}
	if result := cycle(); result.Apply.Applied != 1 || result.Apply.Again != 1 || f.id() == old.SessionID {
		t.Fatalf("an idle file was not folded again: %+v", result.Apply)
	}
	f.removeOld(old)
	f.reload()
	f.check()
	if state := f.state(); state.NativeSnapshot.Path != "" || state.BackingPath != "" {
		t.Fatalf("a whole copy is still kept: %+v", state)
	}
}

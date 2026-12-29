//go:build !windows

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/vfs"
)

const underFireVariable = "CODEXFOLD_TEST_UNDER_FIRE"

// underFire is one process that plays the service and the programs that use the
// files. What it saves in model.json outlives it: what every file holds, and the
// change it is about to make.
type underFire struct {
	Files   map[string][]byte
	Pending map[string][]byte
	What    string
	History []string

	t                       *testing.T
	home, store, native     string
	filesystem              *mountfs.Filesystem
	rng                     *rand.Rand
	known                   map[string]uint64
	knownRoutes, knownPacks map[string]string
	completed               map[string]vfs.SessionDeletion
	issues                  []vfs.SessionStateIssue
}

// Few names, so that each of them is used by one file after another.
var underFireNames = []string{"/sessions/a.jsonl", "/sessions/b.jsonl", "/sessions/c.jsonl"}

func (u *underFire) save() {
	data, _ := json.Marshal(u)
	path := filepath.Join(u.home, "model.json")
	if err := os.WriteFile(path+".new", data, 0o600); err != nil {
		u.t.Fatal(err)
	}
	if err := os.Rename(path+".new", path); err != nil {
		u.t.Fatal(err)
	}
}

func (u *underFire) read(name string) ([]byte, syscall.Errno) {
	attr, errno := u.filesystem.Getattr(name)
	if errno != 0 {
		return nil, errno
	}
	handle, errno := u.filesystem.Open(name, os.O_RDONLY)
	if errno != 0 {
		return nil, errno
	}
	defer u.filesystem.Release(handle)
	buffer := make([]byte, attr.Size)
	n, errno := u.filesystem.Read(handle, buffer, 0)
	return buffer[:n], errno
}

// explain says what happened to the files and how the store looks now.
func (u *underFire) explain() string {
	var out strings.Builder
	fmt.Fprintf(&out, "issues %+v\n", u.issues)
	for _, line := range u.History[max(0, len(u.History)-45):] {
		fmt.Fprintln(&out, line)
	}
	namespace, _ := os.ReadFile(filepath.Join(u.store, "fs", "namespace.json"))
	fmt.Fprintf(&out, "%s\n", namespace)
	for _, folder := range []string{filepath.Join(u.native, "sessions"), filepath.Join(u.store, "fs", "sessions"), filepath.Join(u.store, "fs", "deletions")} {
		entries, _ := os.ReadDir(folder)
		for _, entry := range entries {
			info, err := entry.Info()
			if err != nil || strings.HasPrefix(entry.Name(), ".codexfold-initial") {
				continue
			}
			fmt.Fprintln(&out, folder[len(u.home):], entry.Name(), info.Size())
		}
	}
	states, _ := filepath.Glob(filepath.Join(u.store, "fs", "sessions", "file-*", "*"))
	for _, path := range states {
		if info, err := os.Lstat(path); err == nil {
			fmt.Fprintln(&out, path[len(u.store):], info.Size())
		}
	}
	deletions, _ := vfs.DiscoverSessionDeletions(u.store)
	for _, deletion := range deletions {
		fmt.Fprintln(&out, "deleted", deletion.SessionID, deletion.Route)
	}
	return out.String()
}

// check compares every file with what it must hold.
func (u *underFire) check(when string) {
	u.t.Helper()
	for _, name := range underFireNames {
		got, errno := u.read(name)
		want := u.Files[name]
		if want == nil && errno == syscall.ENOENT || want != nil && errno == 0 && bytes.Equal(got, want) {
			continue
		}
		u.t.Fatalf("%s: %s holds %d bytes (%v), want %d\n%s", when, name, len(got), errno, len(want), u.explain())
	}
}

// start does what the service does before it serves files.
func (u *underFire) start() {
	u.filesystem = mountfs.NewCanonical()
	u.filesystem.SetNativeRoot(u.native)
	if err := u.filesystem.SetManagedStore(u.store); err != nil {
		u.t.Fatalf("%v\n%s", err, u.explain())
	}
	if err := cleanupStaleEnrollments(u.filesystem, u.store); err != nil {
		u.t.Fatal(err)
	}
	u.filesystem.SetPreparedDiscard(func(id string) error { return discardEnrollmentArtifacts(u.store, id) })
	u.filesystem.SetSessionDeletionPublisher(func(state vfs.SessionState, route string) error {
		return publishClientDeletion(u.store, state, route)
	})
	deletions, err := vfs.DiscoverSessionDeletions(u.store)
	if err != nil {
		u.t.Fatal(err)
	}
	for _, deletion := range deletions {
		if err := u.filesystem.HideDeletedSessionAt(deletion.SessionID, deletion.Route); err != nil {
			u.t.Fatal(err)
		}
	}
	u.known, u.knownRoutes, u.knownPacks, u.completed = map[string]uint64{}, map[string]string{}, map[string]string{}, map[string]vfs.SessionDeletion{}
	if err := u.reload(0); err != nil {
		u.t.Fatalf("%v\n%s", err, u.explain())
	}
}

// reload does what the service does every second. Before it serves files it
// clears no deleted session.
func (u *underFire) reload(clearingShare time.Duration) error {
	states, issues, err := vfs.DiscoverSessionStatesDetailedReadOnly(u.store)
	if err != nil {
		return err
	}
	deletions, err := vfs.DiscoverSessionDeletions(u.store)
	if err != nil {
		return err
	}
	clearing := &deletionClearing{store: u.store, share: clearingShare}
	deleted, err, cleanupErr, replay := reconcileManagedSessionDeletionSetRemembering(u.store, u.filesystem, true, deletions, u.known, u.knownRoutes, u.knownPacks, u.completed, clearing.allows)
	cleanupErr = errors.Join(cleanupErr, clearing.Close())
	if err != nil {
		return err
	}
	if cleanupErr != nil {
		return cleanupErr
	}
	if replay.Replayed != 0 {
		if states, issues, err = vfs.DiscoverSessionStatesDetailedReadOnly(u.store); err != nil {
			return err
		}
	}
	states, issues = filterDeletedSessionMetadata(states, issues, deleted)
	if len(issues) != 0 {
		sessions, err := managedRouteSessionsWithIssues(u.home, filepath.Join(u.home, "fold-fs"), u.store, states, issues)
		if err != nil {
			return err
		}
		recovered, err := recoverManagedSessionStateIssues(u.store, sessions, issues, deleted)
		if err != nil {
			return fmt.Errorf("recover %+v: %w", issues, err)
		}
		if recovered {
			if states, issues, err = vfs.DiscoverSessionStatesDetailedReadOnly(u.store); err != nil {
				return err
			}
			states, issues = filterDeletedSessionMetadata(states, issues, deleted)
		}
	}
	u.issues = issues
	if err := u.filesystem.ForgetNamesWithoutState(func(id string, hidden bool) bool {
		return managedObjectGone(u.store, id, hidden, false)
	}); err != nil {
		return err
	}
	routes := u.filesystem.ManagedNamespaceSnapshot().Routes
	for _, state := range states {
		route := routes[state.SessionID]
		if route == "" {
			continue
		}
		if _, mounted := u.known[state.SessionID]; !mounted {
			if demoted, err := u.filesystem.DemoteIfShadowing(state.SessionID); err != nil {
				return err
			} else if demoted {
				u.History = append(u.History, "demoted "+state.SessionID+" at "+route)
				continue
			}
		}
		if u.known[state.SessionID] == state.Generation && u.knownRoutes[state.SessionID] == route {
			continue
		}
		if err := upsertCanonicalManagedState(u.store, u.filesystem, state, route, u.known, u.knownRoutes, u.knownPacks, writtenMountAcknowledgement(u.store, state.SessionID), func(state vfs.SessionState) (*vfs.Session, *pack.Resolver, error) {
			return openManagedNamespaceSession(context.Background(), u.store, state)
		}); err != nil && !strings.Contains(err.Error(), "deletion") {
			return fmt.Errorf("load %s: %w", state.SessionID, err)
		}
	}
	return nil
}

// enroll folds some of the ordinary files.
func (u *underFire) enroll(rng *rand.Rand) error {
	excluded, err := mountfs.EnrollmentExcludedRoutes(u.store)
	if err != nil {
		return err
	}
	for _, name := range underFireNames {
		info, err := os.Lstat(filepath.Join(u.native, name))
		if excluded[name] || err != nil || rng.IntN(2) == 0 {
			continue
		}
		id, err := newEnrollmentID()
		if err != nil {
			return err
		}
		if err := writeJSONAtomically(filepath.Join(enrollmentRequestDirectory(u.store), id+".json"), enrollmentRequest{ID: id, Route: name, Observed: mountfs.NativeFileIdentity(info)}); err != nil {
			return err
		}
	}
	return processEnrollmentRequests(context.Background(), u.filesystem, u.home, u.store)
}

func (u *underFire) pack(ctx context.Context) error {
	return runEnrollmentCommand(ctx, []string{"pack", "build", "--codex-home", u.home, "--store", u.store})
}

// background does one of the things the service does while files are used.
func (u *underFire) background(rng *rand.Rand) error {
	switch rng.IntN(7) {
	case 0:
		return u.filesystem.RetryNativeCleanups()
	case 1:
		return u.filesystem.RetireReplacedFiles(context.Background())
	case 2:
		return u.filesystem.FoldNativeReplacements(context.Background(), func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
			return prepareNamespaceReplacement(ctx, u.store, source, id)
		})
	case 3:
		return u.reload(1 + time.Duration(rng.IntN(2))*time.Hour)
	case 4:
		// Both refuse when a file changes meanwhile. runUnderFire checks that
		// packing works.
		if u.pack(context.Background()) == nil {
			_ = runEnrollmentCommand(context.Background(), []string{"pack", "retire-loose", "--codex-home", u.home, "--store", u.store, "--apply"})
		}
		return nil
	default:
		return u.enroll(rng)
	}
}

// change does one thing a program does to files.
func (u *underFire) change() {
	name := underFireNames[u.rng.IntN(len(underFireNames))]
	old, changes := u.Files[name], map[string][]byte{}
	fresh := []byte(fmt.Sprintf("{\"n\":%d,\"x\":%q}\n", u.rng.Uint64(), strings.Repeat("x", u.rng.IntN(3000))))
	other := underFireNames[u.rng.IntN(len(underFireNames))]
	what := []string{"replace", "create", "remove", "append", "truncate", "overwrite", "rename"}[u.rng.IntN(7)]
	switch {
	case old == nil:
		what = []string{"replace", "create"}[u.rng.IntN(2)]
	case old != nil && what == "create":
		what = "remove"
	case what == "rename" && other == name:
		what = "append"
	}
	size := 0
	switch what {
	case "replace", "create":
		changes[name] = fresh
	case "remove":
		changes[name] = nil
	case "append":
		changes[name] = append(bytes.Clone(old), fresh...)
	case "truncate":
		size = u.rng.IntN(len(old) + 1)
		changes[name] = append([]byte{}, old[:size]...)
	case "overwrite":
		changes[name] = append([]byte{}, old...)
		copy(changes[name], "OVER")
	case "rename":
		changes[name], changes[other] = nil, old
	}
	u.What, u.Pending = what+" "+name+" "+other, changes
	u.History = append(u.History, fmt.Sprintf("%s folded=%t", u.What, u.filesystem.Folded(name)))
	u.save()
	fail := func(errno error) {
		u.t.Helper()
		if !errors.Is(errno, syscall.Errno(0)) {
			u.t.Fatalf("%s: %v\n%s", u.What, errno, u.explain())
		}
	}
	write := func(name string, flags int, data []byte, offset int) {
		handle, errno := u.filesystem.Open(name, flags)
		fail(errno)
		_, errno = u.filesystem.Write(handle, data, int64(offset))
		fail(errno)
		fail(u.filesystem.Release(handle))
	}
	switch what {
	case "replace":
		write(name+".tmp", os.O_RDWR|os.O_CREATE|os.O_TRUNC, fresh, 0)
		fail(u.filesystem.Rename(name+".tmp", name))
	case "create":
		write(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, fresh, 0)
	case "remove":
		fail(u.filesystem.Unlink(name))
	case "append":
		write(name, os.O_RDWR, fresh, len(old))
	case "truncate":
		handle, errno := u.filesystem.Open(name, os.O_RDWR)
		fail(errno)
		fail(u.filesystem.Truncate(handle, int64(size)))
		fail(u.filesystem.Release(handle))
	case "overwrite":
		write(name, os.O_RDWR, changes[name][:min(4, len(old))], 0)
	case "rename":
		fail(u.filesystem.Rename(name, other))
	}
	for name, content := range changes {
		u.Files[name] = content
	}
	u.Pending = nil
	u.save()
}

// Files are created, replaced, changed, renamed and deleted while the service
// folds, packs and cleans up, and the process is killed at any moment and started
// again. Every file must always hold what was written last. The change that was
// cut off happened, or it did not.
//
// CODEXFOLD_TEST_SECONDS makes it run longer than the few seconds of a normal
// run, and CODEXFOLD_TEST_SEED makes it do something else.
func TestNamesUnderFire(t *testing.T) {
	if home := os.Getenv(underFireVariable); home != "" {
		runUnderFire(t, home)
		return
	}
	seconds, _ := strconv.Atoi(os.Getenv("CODEXFOLD_TEST_SECONDS"))
	first, _ := strconv.Atoi(os.Getenv("CODEXFOLD_TEST_SEED"))
	starts, homes, changes, folded := 0, 0, 0, 0
	for end := time.Now().Add(time.Duration(max(seconds, 5)) * time.Second); time.Now().Before(end); homes++ {
		home := t.TempDir()
		seedPublishedPackForTest(t, home, filepath.Join(home, "fold-store")) // folding needs a pack
		for round := 0; round < 25 && time.Now().Before(end); round++ {
			starts++
			child := exec.Command(os.Args[0], "-test.run", "^TestNamesUnderFire$")
			child.Env = append(os.Environ(), underFireVariable+"="+home, fmt.Sprintf("CODEXFOLD_TEST_SEED=%d", (first+homes)*1000+round))
			output, err := child.CombinedOutput()
			if err != nil && !strings.Contains(err.Error(), "killed") {
				t.Fatalf("home %d start %d: %v\n%s", homes, round, err, output)
			}
		}
		if data, err := os.ReadFile(filepath.Join(home, "model.json")); err == nil {
			changes += bytes.Count(data, []byte("folded="))
			folded += bytes.Count(data, []byte("folded=true"))
		}
		_ = os.RemoveAll(home)
	}
	t.Logf("%d homes, %d starts, %d changes, %d of them of a folded file", homes, starts, changes, folded)
}

func runUnderFire(t *testing.T, home string) {
	seed, _ := strconv.ParseUint(os.Getenv("CODEXFOLD_TEST_SEED"), 10, 64)
	u := &underFire{t: t, home: home, store: filepath.Join(home, "fold-store"), native: filepath.Join(home, "fold-native"), Files: map[string][]byte{}, rng: rand.New(rand.NewPCG(seed, 1))}
	if data, err := os.ReadFile(filepath.Join(home, "model.json")); err == nil {
		if err := json.Unmarshal(data, u); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(os.MkdirAll(filepath.Join(u.native, "sessions"), 0o700), os.MkdirAll(enrollmentRequestDirectory(u.store), 0o700), os.MkdirAll(filepath.Join(u.store, "fs"), 0o700)); err != nil {
		t.Fatal(err)
	}
	runEnrollmentCommand = func(ctx context.Context, args []string) error {
		root := NewRootCommand()
		root.SetOut(io.Discard)
		root.SetErr(io.Discard)
		root.SetArgs(args)
		return root.ExecuteContext(ctx)
	}
	u.History = append(u.History, "--- start")
	u.start()
	if u.Pending != nil {
		// Cut off: all of it happened, or nothing.
		done := true
		for name, content := range u.Pending {
			got, errno := u.read(name)
			if errno == syscall.ENOENT {
				got = nil
			}
			done = done && (got == nil) == (content == nil) && bytes.Equal(got, content)
		}
		u.History = append(u.History, fmt.Sprintf("cut off: %s, done=%t", u.What, done))
		if done {
			for name, content := range u.Pending {
				u.Files[name] = content
			}
		} else if strings.HasPrefix(u.What, "create ") || strings.HasPrefix(u.What, "append ") {
			// The new file can be there without its content.
			for name, content := range u.Pending {
				if got, errno := u.read(name); errno == 0 && bytes.HasPrefix(content, got) && len(got) >= len(u.Files[name]) {
					u.Files[name] = got
				}
			}
		}
		u.Pending = nil
	}
	u.check("after a start")
	u.save()
	if u.rng.IntN(3) == 0 {
		if err := u.pack(context.Background()); err != nil {
			t.Fatalf("nothing can be packed: %v\n%s", err, u.explain())
		}
		u.check("after packing")
	}
	var wait sync.WaitGroup
	stop := make(chan struct{})
	problem := make(chan error, 1)
	wait.Add(1)
	go func() {
		defer wait.Done()
		rng := rand.New(rand.NewPCG(seed, 2))
		for {
			select {
			case <-stop:
				return
			default:
			}
			if err := u.background(rng); err != nil && !strings.Contains(err.Error(), "already held") && !strings.Contains(err.Error(), "busy") && !strings.Contains(err.Error(), "publication is in progress") && !errors.Is(err, os.ErrNotExist) {
				select {
				case problem <- err:
				default:
				}
			}
			time.Sleep(time.Duration(rng.IntN(3)) * time.Millisecond)
		}
	}()
	go func() {
		time.Sleep(time.Duration(u.rng.IntN(1_500_000)) * time.Microsecond)
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	}()
	kill := time.Now().Add(3 * time.Second)
	for time.Now().Before(kill) {
		u.change()
		u.check("after " + u.What)
		if u.rng.IntN(3) == 0 {
			time.Sleep(time.Duration(u.rng.IntN(150)) * time.Millisecond)
			u.check("later, after " + u.What)
		}
		select {
		case err := <-problem:
			t.Fatalf("background: %v\n%s", err, u.explain())
		default:
		}
	}
	close(stop)
	wait.Wait()
}

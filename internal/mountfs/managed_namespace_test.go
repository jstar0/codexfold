package mountfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/vfs"
)

func namespaceFixture(t *testing.T) (*Filesystem, string, string, string, []byte) {
	t.Helper()
	root := t.TempDir()
	store, native := filepath.Join(root, "store"), filepath.Join(root, "native")
	route := "/sessions/2026/10/15/rollout-user-thread.jsonl"
	if err := os.MkdirAll(filepath.Dir(nativePathFromRoot(native, route)), 0700); err != nil {
		t.Fatal(err)
	}
	source := []byte("{\"type\":\"session_meta\",\"payload\":{\"id\":\"user-thread\",\"model_provider\":\"openai\"}}\n{\"type\":\"event_msg\",\"payload\":{\"type\":\"user_message\",\"message\":\"original history\"}}\n")
	if mb, _ := strconv.Atoi(os.Getenv("CODEXFOLD_NAMESPACE_LIVE_MB")); mb > 0 && t.Name() == "TestManagedNamespaceMountedJstarctlRebind" {
		record := append([]byte("{\"type\":\"event_msg\",\"payload\":{\"message\":\""), bytes.Repeat([]byte("content "), 512)...)
		record = append(record, []byte("\"}}\n")...)
		source = append(source, bytes.Repeat(record, (mb<<20)/len(record))...)
		t.Logf("large folded fixture: %d bytes", len(source))
	}
	input := filepath.Join(root, "input.jsonl")
	if err := os.WriteFile(input, source, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := fold.Fold(context.Background(), fold.Session{ID: "user-thread", RolloutPath: input}, fold.FoldOptions{StoreDir: store, Apply: true, Opaque: true})
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := fold.LoadManifestPath(result.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	session, err := vfs.OpenSession(context.Background(), vfs.SessionOptions{Root: store, ManifestPath: result.ManifestPath, Manifest: manifest, Reader: &namespaceObjectReader{loose: fold.NewObjectStore(store)}, NativeSnapshot: vfs.NativeFile{Path: input, Bytes: result.SourceBytes, SHA256: result.SourceSHA256}})
	if err != nil {
		t.Fatal(err)
	}
	f := NewCanonical()
	f.SetNativeRoot(native)
	if err := f.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	if err := f.AddSessionAt("user-thread", route, session); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.CloseSessions() })
	return f, store, native, route, source
}

func namespaceRead(t *testing.T, f *Filesystem, name string) []byte {
	t.Helper()
	h, errno := f.Open(name, os.O_RDONLY)
	if errno != 0 {
		t.Fatalf("open %s: %v", name, errno)
	}
	defer f.Release(h)
	attr, errno := f.Getattr(name)
	if errno != 0 {
		t.Fatal(errno)
	}
	b := make([]byte, attr.Size+100)
	n, errno := f.Read(h, b, 0)
	if errno != 0 {
		t.Fatal(errno)
	}
	return b[:n]
}

func namespaceWriteTemporary(t *testing.T, f *Filesystem, name string, data []byte) {
	t.Helper()
	h, errno := f.Open(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if errno != 0 {
		t.Fatal(errno)
	}
	if n, errno := f.Write(h, data, 0); errno != 0 || n != len(data) {
		t.Fatalf("temporary write: %d %v", n, errno)
	}
	if errno := f.Fsync(h); errno != 0 {
		t.Fatal(errno)
	}
	if errno := f.Release(h); errno != 0 {
		t.Fatal(errno)
	}
}

func namespacePrepare(t *testing.T, store string) func(context.Context, string, string) (*vfs.Session, io.Closer, error) {
	t.Helper()
	return func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
		result, err := fold.Fold(ctx, fold.Session{ID: id, RolloutPath: source}, fold.FoldOptions{StoreDir: store, Apply: true, Opaque: true})
		if err != nil {
			return nil, nil, err
		}
		snapshot := filepath.Join(store, "fs", "snapshots", id, "native.jsonl")
		if err := os.MkdirAll(filepath.Dir(snapshot), 0700); err != nil {
			return nil, nil, err
		}
		input, err := os.Open(source)
		if err != nil {
			return nil, nil, err
		}
		defer input.Close()
		output, err := os.Create(snapshot)
		if err != nil {
			return nil, nil, err
		}
		_, copyErr := io.Copy(output, input)
		closeErr := output.Close()
		if copyErr != nil {
			return nil, nil, copyErr
		}
		if closeErr != nil {
			return nil, nil, closeErr
		}
		manifest, err := fold.LoadManifestPath(result.ManifestPath)
		if err != nil {
			return nil, nil, err
		}
		session, err := vfs.OpenSession(ctx, vfs.SessionOptions{Root: store, ManifestPath: result.ManifestPath, Manifest: manifest, Reader: &namespaceObjectReader{loose: fold.NewObjectStore(store)}, NativeSnapshot: vfs.NativeFile{Path: snapshot, Bytes: result.SourceBytes, SHA256: result.SourceSHA256}})
		return session, nil, err
	}
}

func TestManagedNamespaceRebindBackupReplacementAndReload(t *testing.T) {
	f, store, native, route, original := namespaceFixture(t)
	backup := route + ".20261015_000000.bak"
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.rollout-user-thread.jsonl.rebind-test"
	rewritten := bytes.ReplaceAll(original, []byte("openai"), []byte("main"))
	old, errno := f.Open(route, os.O_RDONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	defer f.Release(old)
	namespaceWriteTemporary(t, f, temporary, rewritten)
	if errno := f.Rename(route, backup); errno != 0 {
		t.Fatalf("backup: %v", errno)
	}
	if _, errno := f.Getattr(route); errno != syscall.ENOENT {
		t.Fatalf("source remained: %v", errno)
	}
	if !bytes.Equal(namespaceRead(t, f, backup), original) {
		t.Fatal("backup changed")
	}
	// A stale SQLite poll must not put the backup back at the original route.
	if err := f.MoveSessionAt("user-thread", route); err != nil {
		t.Fatal(err)
	}
	if _, errno := f.Getattr(route); errno != syscall.ENOENT {
		t.Fatal("stale index resurrected source")
	}
	if errno := f.Rename(temporary, route); errno != 0 {
		t.Fatalf("replace: %v", errno)
	}
	if !bytes.Equal(namespaceRead(t, f, route), rewritten) {
		t.Fatal("new file differs")
	}
	if !bytes.Equal(namespaceRead(t, f, backup), original) {
		t.Fatal("replacement rewrote backup")
	}
	b := make([]byte, len(original)+1)
	if n, errno := f.Read(old, b, 0); errno != 0 || !bytes.Equal(b[:n], original) {
		t.Fatal("old descriptor changed identity")
	}
	if _, errno := f.Getattr(temporary); errno != syscall.ENOENT {
		t.Fatal("temporary remained visible")
	}
	if _, err := os.Stat(nativePathFromRoot(native, backup)); !os.IsNotExist(err) {
		t.Fatal("backup was expanded to a raw file")
	}
	if err := f.FoldNativeReplacements(context.Background(), namespacePrepare(t, store)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(namespaceRead(t, f, route), rewritten) || !bytes.Equal(namespaceRead(t, f, backup), original) {
		t.Fatal("background folding changed either file")
	}
	if _, err := os.Stat(nativePathFromRoot(native, route)); !os.IsNotExist(err) {
		t.Fatal("background cutover left the native current path")
	}
	// Reconstruct solely from durable names and ordinary managed session state.
	reloaded := NewCanonical()
	reloaded.SetNativeRoot(native)
	if err := reloaded.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reloaded.CloseSessions() })
	states, err := vfs.DiscoverSessionStates(store)
	if err != nil {
		t.Fatal(err)
	}
	routes, err := ManagedNamespaceRoutes(store)
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range states {
		name := routes[state.SessionID]
		if name == "" {
			continue
		}
		manifest, err := fold.LoadManifestPath(state.ManifestPath)
		if err != nil {
			t.Fatal(err)
		}
		session, err := vfs.OpenSession(context.Background(), vfs.SessionOptions{Root: store, ManifestPath: state.ManifestPath, Manifest: manifest, Reader: &namespaceObjectReader{loose: fold.NewObjectStore(store)}, NativeSnapshot: state.NativeSnapshot})
		if err != nil {
			t.Fatal(err)
		}
		if err := reloaded.UpsertSessionAt(state.SessionID, name, session); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(namespaceRead(t, reloaded, route), rewritten) || !bytes.Equal(namespaceRead(t, reloaded, backup), original) {
		t.Fatal("durable rename did not survive reload")
	}
	// Rollback is also a normal rename, not deletion of either source tree.
	if errno := reloaded.Rename(backup, route); errno != 0 {
		t.Fatalf("restore: %v", errno)
	}
	if !bytes.Equal(namespaceRead(t, reloaded, route), original) {
		t.Fatal("backup restore failed")
	}
}

func TestManagedNamespaceDirectReplacementPreservesOpenTarget(t *testing.T) {
	f, store, _, route, original := namespaceFixture(t)
	old, errno := f.Open(route, os.O_RDONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	defer f.Release(old)
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.replace.tmp"
	want := []byte("{\"new\":true}\n")
	namespaceWriteTemporary(t, f, temporary, want)
	if errno := f.Rename(temporary, route); errno != 0 {
		t.Fatal(errno)
	}
	if !bytes.Equal(namespaceRead(t, f, route), want) {
		t.Fatal("replacement missing")
	}
	b := make([]byte, len(original)+1)
	if n, errno := f.Read(old, b, 0); errno != 0 || !bytes.Equal(b[:n], original) {
		t.Fatal("replaced open descriptor changed")
	}
	if err := f.RetireReplacedFiles(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := vfs.LoadSessionDeletion(store, "user-thread"); err != nil {
		t.Fatalf("overwritten inode was not scheduled for reclamation: %v", err)
	}
	if n, errno := f.Read(old, b, 0); errno != 0 || !bytes.Equal(b[:n], original) {
		t.Fatal("retirement broke old descriptor")
	}
	if !bytes.Equal(namespaceRead(t, f, route), want) {
		t.Fatal("retirement hid replacement")
	}
}

func TestManagedNamespaceBackupCanBeDeletedWithoutDeletingReplacement(t *testing.T) {
	f, store, _, route, original := namespaceFixture(t)
	f.SetSessionDeletionPublisher(func(state vfs.SessionState, name string) error {
		_, err := vfs.PublishSessionDeletion(store, state, name)
		return err
	})
	backup := route + ".bak"
	if errno := f.Rename(route, backup); errno != 0 {
		t.Fatal(errno)
	}
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.rebind-test"
	want := bytes.ReplaceAll(original, []byte("openai"), []byte("main"))
	namespaceWriteTemporary(t, f, temporary, want)
	if errno := f.Rename(temporary, route); errno != 0 {
		t.Fatal(errno)
	}
	if errno := f.Unlink(backup); errno != 0 {
		t.Fatalf("delete backup: %v", errno)
	}
	if !bytes.Equal(namespaceRead(t, f, route), want) {
		t.Fatal("backup deletion removed current file")
	}
}

func TestManagedNamespaceFailedReplacementRestoresBackup(t *testing.T) {
	f, _, _, route, original := namespaceFixture(t)
	backup := route + ".bak"
	if errno := f.Rename(route, backup); errno != 0 {
		t.Fatal(errno)
	}
	if errno := f.Rename(filepath.ToSlash(filepath.Dir(route))+"/.missing-rebind", route); errno != syscall.ENOENT {
		t.Fatalf("missing source: %v", errno)
	}
	if errno := f.Rename(backup, route); errno != 0 {
		t.Fatal(errno)
	}
	if !bytes.Equal(namespaceRead(t, f, route), original) {
		t.Fatal("failed replacement lost history")
	}
}

func namespaceNativeReplacement(t *testing.T, f *Filesystem, route string, content []byte) {
	t.Helper()
	temporary := filepath.ToSlash(filepath.Dir(route)) + "/.replacement"
	namespaceWriteTemporary(t, f, temporary, content)
	if errno := f.Rename(temporary, route); errno != 0 {
		t.Fatal(errno)
	}
}

func TestManagedNamespaceRestoreBeforeBackgroundFold(t *testing.T) {
	f, store, native, route, original := namespaceFixture(t)
	backup := route + ".bak"
	if errno := f.Rename(route, backup); errno != 0 {
		t.Fatal(errno)
	}
	namespaceNativeReplacement(t, f, route, []byte("{\"replacement\":true}\n"))
	if errno := f.Rename(backup, route); errno != 0 {
		t.Fatal(errno)
	}
	if err := f.FoldNativeReplacements(context.Background(), func(context.Context, string, string) (*vfs.Session, io.Closer, error) {
		t.Fatal("restored file was queued for native folding")
		return nil, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(namespaceRead(t, f, route), original) {
		t.Fatal("restored backup changed")
	}
	if _, err := os.Stat(nativePathFromRoot(native, route)); !os.IsNotExist(err) {
		t.Fatal("replaced native bytes leaked")
	}
	n, err := readManagedNamespace(store)
	if err != nil || len(n.Native) != 0 {
		t.Fatalf("stale native authority after restore: %+v %v", n, err)
	}
}

func TestManagedNamespaceBackgroundFoldSkipsOpenNativeHandle(t *testing.T) {
	f, store, _, route, _ := namespaceFixture(t)
	want := []byte("{\"replacement\":true}\n")
	namespaceNativeReplacement(t, f, route, want)
	handle, errno := f.Open(route, os.O_WRONLY|os.O_APPEND)
	if errno != 0 {
		t.Fatal(errno)
	}
	if err := f.FoldNativeReplacements(context.Background(), func(context.Context, string, string) (*vfs.Session, io.Closer, error) {
		t.Fatal("attempted compression while native descriptor was open")
		return nil, nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	if errno := f.Release(handle); errno != 0 {
		t.Fatal(errno)
	}
	if err := f.FoldNativeReplacements(context.Background(), namespacePrepare(t, store)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(namespaceRead(t, f, route), want) {
		t.Fatal("closed native handle did not fold correctly")
	}
}

func TestManagedNamespaceConcurrentChangesDoNotCommitStaleFold(t *testing.T) {
	for _, action := range []string{"append", "unlink", "rename", "restore"} {
		t.Run(action, func(t *testing.T) {
			f, store, _, route, original := namespaceFixture(t)
			backup := route + ".bak"
			if errno := f.Rename(route, backup); errno != 0 {
				t.Fatal(errno)
			}
			content := []byte("{\"replacement\":true}\n")
			namespaceNativeReplacement(t, f, route, content)
			prepare := namespacePrepare(t, store)
			err := f.FoldNativeReplacements(context.Background(), func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
				session, closer, err := prepare(ctx, source, id)
				if err != nil {
					return session, closer, err
				}
				switch action {
				case "append":
					h, errno := f.Open(route, os.O_WRONLY|os.O_APPEND)
					if errno != 0 {
						t.Fatal(errno)
					}
					tail := []byte("{\"tail\":true}\n")
					if _, errno := f.Write(h, tail, int64(len(content))); errno != 0 {
						t.Fatal(errno)
					}
					if errno := f.Release(h); errno != 0 {
						t.Fatal(errno)
					}
					content = append(content, tail...)
				case "unlink":
					if errno := f.Unlink(route); errno != 0 {
						t.Fatal(errno)
					}
				case "rename":
					if errno := f.Rename(route, route+".moved"); errno != 0 {
						t.Fatal(errno)
					}
				case "restore":
					if errno := f.Rename(backup, route); errno != 0 {
						t.Fatal(errno)
					}
				}
				return session, closer, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			switch action {
			case "append":
				if !bytes.Equal(namespaceRead(t, f, route), content) {
					t.Fatal("lost concurrent append")
				}
			case "unlink", "rename":
				if _, errno := f.Getattr(route); errno != syscall.ENOENT {
					t.Fatal("stale fold resurrected source")
				}
				if action == "rename" && !bytes.Equal(namespaceRead(t, f, route+".moved"), content) {
					t.Fatal("lost renamed replacement")
				}
			case "restore":
				if !bytes.Equal(namespaceRead(t, f, route), original) {
					t.Fatal("stale fold overwrote restored backup")
				}
			}
		})
	}
}

func TestManagedNamespaceNativeRenameIntentReplay(t *testing.T) {
	for _, committed := range []bool{false, true} {
		t.Run(strconv.FormatBool(committed), func(t *testing.T) {
			f, store, native, route, original := namespaceFixture(t)
			temporary := filepath.ToSlash(filepath.Dir(route)) + "/.rebind-interrupted"
			content := []byte("{\"new\":true}\n")
			namespaceWriteTemporary(t, f, temporary, content)
			info, err := os.Stat(nativePathFromRoot(native, temporary))
			if err != nil {
				t.Fatal(err)
			}
			f.mu.Lock()
			n := f.cloneManagedNamespaceLocked()
			n.Move = &nativeRenameIntent{Source: temporary, Target: route, ObjectID: fileObjectIdentity(info), Displaced: "user-thread"}
			if n.Move.ObjectID == "" {
				digest := sha256.Sum256(content)
				n.Move.SHA256 = hex.EncodeToString(digest[:])
			}
			err = f.publishManagedNamespaceLocked(n)
			f.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if committed {
				if err := os.Rename(nativePathFromRoot(native, temporary), nativePathFromRoot(native, route)); err != nil {
					t.Fatal(err)
				}
			}
			reloaded := NewCanonical()
			reloaded.SetNativeRoot(native)
			if err := reloaded.SetManagedStore(store); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { reloaded.CloseSessions() })
			if err := reloaded.AddSessionAt("user-thread", route, f.sessions["user-thread"]); err != nil {
				t.Fatal(err)
			}
			want := original
			if committed {
				want = content
			}
			if !bytes.Equal(namespaceRead(t, reloaded, route), want) {
				t.Fatal("intent replay chose wrong inode")
			}
		})
	}
}

func TestManagedNamespaceFailedFoldWaitsForTheFileToChange(t *testing.T) {
	f, store, _, route, _ := namespaceFixture(t)
	namespaceNativeReplacement(t, f, route, []byte("{\"replacement\":1}\n"))
	attempts := 0
	failing := func(context.Context, string, string) (*vfs.Session, io.Closer, error) {
		attempts++
		return nil, nil, errors.New("fold failed")
	}
	if err := f.FoldNativeReplacements(context.Background(), failing); err == nil || attempts != 1 {
		t.Fatalf("first fold: attempts=%d err=%v", attempts, err)
	}
	// The same unchanged file is not folded again on every pass.
	if err := f.FoldNativeReplacements(context.Background(), failing); err != nil || attempts != 1 {
		t.Fatalf("unchanged failed replacement was folded again: attempts=%d err=%v", attempts, err)
	}
	// It is retried soon, and after every further failure twice as much later.
	passed := func(wait time.Duration) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for name, failed := range f.failedReplacements {
			failed.at = failed.at.Add(-wait)
			f.failedReplacements[name] = failed
		}
	}
	for i, wait := range []time.Duration{10, 20, 40, 80, 160, 320, 600, 600} {
		passed(wait*time.Second - 5*time.Second)
		if err := f.FoldNativeReplacements(context.Background(), failing); err != nil || attempts != i+1 {
			t.Fatalf("failure %d was retried too early: attempts=%d err=%v", i+1, attempts, err)
		}
		passed(5 * time.Second)
		if err := f.FoldNativeReplacements(context.Background(), failing); err == nil || attempts != i+2 {
			t.Fatalf("failure %d was not retried in time: attempts=%d err=%v", i+1, attempts, err)
		}
	}
	// And at once when the file changes.
	want := []byte("{\"replacement\":2}\n")
	namespaceNativeReplacement(t, f, route, want)
	if err := f.FoldNativeReplacements(context.Background(), namespacePrepare(t, store)); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(namespaceRead(t, f, route), want) {
		t.Fatal("changed replacement was not folded")
	}
	if len(f.failedReplacements) != 0 {
		t.Fatalf("folded replacement stayed remembered as failed: %#v", f.failedReplacements)
	}
}

// Switching folding off, or a restore that starts, ends a pass at the next file.
func TestAStoppedFoldLeavesTheNextReplacementAlone(t *testing.T) {
	f, store, native, route, _ := namespaceFixture(t)
	second := route + ".second"
	if errno := f.Rename(route, second); errno != 0 {
		t.Fatal(errno)
	}
	namespaceNativeReplacement(t, f, route, []byte("{\"replacement\":1}\n"))
	namespaceNativeReplacement(t, f, second, []byte("{\"replacement\":2}\n"))
	folds := 0
	prepare := func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
		folds++
		return namespacePrepare(t, store)(ctx, source, id)
	}
	left := func() (count int) {
		for _, name := range []string{route, second} {
			if _, err := os.Lstat(filepath.Join(native, name)); err == nil {
				count++
			}
		}
		return count
	}
	if left() != 2 {
		t.Fatalf("%d of 2 replacements wait", left())
	}
	rests := 0
	rest := func(ctx context.Context, worked time.Duration) {
		rests++
		if folds != 1 || left() != 1 || worked <= 0 {
			t.Fatalf("rest at folds=%d left=%d worked=%v", folds, left(), worked)
		}
	}
	f.SetReplacementFoldPacing(rest, func() bool { return rests == 1 }, nil)
	if err := f.FoldNativeReplacements(t.Context(), prepare); err != nil || folds != 1 || left() != 1 {
		t.Fatalf("after the stop: folds=%d left=%d err=%v", folds, left(), err)
	}
	f.SetReplacementFoldPacing(rest, func() bool { return false }, nil)
	if err := f.FoldNativeReplacements(t.Context(), prepare); err != nil || folds != 2 || left() != 0 {
		t.Fatalf("folding again: folds=%d left=%d err=%v", folds, left(), err)
	}
	if rests != 1 {
		t.Fatalf("rested %d times, want once between the two files", rests)
	}
}

// A program may replace a file every minute. Each fold would leave an old copy.
func TestAReplacementWaitsAsLongAsAnyOtherFile(t *testing.T) {
	f, store, native, route, _ := namespaceFixture(t)
	source := filepath.Join(native, route)
	stableFor := time.Hour
	f.SetReplacementFoldPacing(nil, nil, func() time.Duration { return stableFor })
	pass := func() (folded bool) {
		t.Helper()
		if err := f.FoldNativeReplacements(t.Context(), namespacePrepare(t, store)); err != nil {
			t.Fatal(err)
		}
		_, err := os.Lstat(source)
		return errors.Is(err, os.ErrNotExist)
	}
	replace := func(age time.Duration) {
		t.Helper()
		namespaceNativeReplacement(t, f, route, []byte("{\"replacement\":"+age.String()+"}\n"))
		written := time.Now().Add(-age)
		if err := os.Chtimes(source, written, written); err != nil {
			t.Fatal(err)
		}
	}
	seenFor := func(age time.Duration) {
		t.Helper()
		seen, ok := f.seenReplacements[route]
		if !ok {
			t.Fatal("the waiting file was not noted")
		}
		seen.since = time.Now().Add(-age)
		f.seenReplacements[route] = seen
	}

	pass()
	replace(time.Minute)
	if pass() {
		t.Fatal("folded a minute after it was written")
	}
	seenFor(2 * time.Hour)
	if pass() {
		t.Fatal("folded although it was written a minute ago")
	}
	// Moved here with an old time.
	replace(3 * time.Hour)
	if pass() || pass() {
		t.Fatal("folded as soon as it was moved here")
	}
	seenFor(59 * time.Minute)
	if pass() {
		t.Fatal("folded before the hour was over")
	}
	seenFor(61 * time.Minute)
	if !pass() || len(f.seenReplacements) != 1 {
		t.Fatal("not folded after an hour")
	}
	if pass(); len(f.seenReplacements) != 0 {
		t.Fatal("a folded file is still noted as waiting")
	}

	// A shorter time set while the service runs counts at the next pass.
	replace(3 * time.Minute)
	pass()
	seenFor(3 * time.Minute)
	if pass() {
		t.Fatal("folded before the hour was over")
	}
	stableFor = 2 * time.Minute
	if !pass() {
		t.Fatal("the new time was not used")
	}

	// After a restart nobody knows when the file came. Its own time decides.
	stableFor = time.Hour
	replace(3 * time.Hour)
	f.seenReplacements = nil
	if !pass() {
		t.Fatal("an old file waits again after a restart")
	}
	replace(time.Minute)
	f.seenReplacements = nil
	if pass() {
		t.Fatal("a restart cut the wait short")
	}
}

// A deletion hides its name for good, but not a file that takes the name later:
// not when that file is created, folded, unfolded or deleted, and not after a
// restart.
func TestDeletedNameCanBeUsedAgain(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	name := "/sessions/a.jsonl"
	target := filepath.Join(native, "sessions", "a.jsonl")
	var filesystem *Filesystem
	var deleted []string
	restart := func() {
		t.Helper()
		folded := map[string]*vfs.Session{}
		if filesystem != nil {
			folded = filesystem.sessions
		}
		filesystem = NewCanonical()
		filesystem.SetNativeRoot(native)
		if err := filesystem.SetManagedStore(store); err != nil {
			t.Fatal(err)
		}
		filesystem.SetSessionDeletionPublisher(func(state vfs.SessionState, _ string) error {
			deleted = append(deleted, state.SessionID)
			return nil
		})
		for _, id := range deleted {
			if err := filesystem.HideDeletedSessionAt(id, name); err != nil {
				t.Fatal(err)
			}
		}
		for id, session := range folded {
			if err := filesystem.UpsertSessionAt(id, name, session); err != nil {
				t.Fatal(err)
			}
		}
	}
	want := func(content string) {
		t.Helper()
		attribute, errno := filesystem.Getattr(name)
		if errno != 0 || attribute.Size != int64(len(content)) {
			t.Fatalf("%+v %v, want %q", attribute, errno, content)
		}
		if entries, errno := filesystem.ReadDir("/sessions"); errno != 0 || !slices.Equal(entries, []string{"a.jsonl"}) {
			t.Fatalf("the folder lists %v %v", entries, errno)
		}
	}
	unlink := func() {
		t.Helper()
		if errno := filesystem.Unlink(name); errno != 0 {
			t.Fatal(errno)
		}
		if _, errno := filesystem.Open(name, os.O_RDWR); errno != syscall.ENOENT {
			t.Fatalf("opened a deleted session: %v", errno)
		}
	}
	restart()
	if err := filesystem.AddSessionAt("a", name, mountSessionFixture(t, "a", []byte("old\n"))); err != nil {
		t.Fatal(err)
	}
	unlink()
	for _, content := range []string{"new\n", "newer\n"} {
		handle, errno := filesystem.Open(name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
		if errno != 0 {
			t.Fatal(errno)
		}
		if _, errno := filesystem.Write(handle, []byte(content), 0); errno != 0 {
			t.Fatal(errno)
		}
		if errno := filesystem.Release(handle); errno != 0 {
			t.Fatal(errno)
		}
		if _, errno := filesystem.Open(name, os.O_RDWR|os.O_CREATE|os.O_EXCL); errno != syscall.EEXIST && !errors.Is(errno, os.ErrExist) {
			t.Fatalf("created an existing file: %v", errno)
		}
		want(content)
		restart()
		want(content)

		fold := func() string {
			t.Helper()
			id := ""
			err := filesystem.FoldNativeReplacements(t.Context(), func(_ context.Context, source, reserved string) (*vfs.Session, io.Closer, error) {
				id = reserved
				data, err := os.ReadFile(source)
				return mountSessionFixture(t, reserved, data), nil, err
			})
			if err != nil || filesystem.paths[name] == "" {
				t.Fatalf("not folded: %v", err)
			}
			if _, err := os.Stat(target); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the original is still there: %v", err)
			}
			return id
		}
		before, _ := filesystem.Getattr(name)
		id := fold()
		want(content)
		if after, _ := filesystem.Getattr(name); !after.ModTime.Equal(before.ModTime) || after.Mode != before.Mode {
			t.Fatalf("folding changed the file from %+v to %+v", before, after)
		}
		restart()
		if err := filesystem.FoldNativeReplacements(t.Context(), nil); err != nil {
			t.Fatal(err)
		}
		want(content)

		// Unfold it, as rollback does.
		if err := filesystem.RemoveSession(id); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := filesystem.ForgetManagedName(id); err != nil {
			t.Fatal(err)
		}
		want(content)
		restart()
		want(content)

		fold()
		unlink()
		restart()
		if _, errno := filesystem.Getattr(name); errno != syscall.ENOENT {
			t.Fatalf("a deleted session came back: %v", errno)
		}
	}

	// What is deleted is deleted, also when that cannot be written down.
	handle, errno := filesystem.Open(name, os.O_RDWR|os.O_CREATE|os.O_EXCL)
	if errno != 0 {
		t.Fatal(errno)
	}
	if errno := filesystem.Release(handle); errno != 0 {
		t.Fatal(errno)
	}
	folder := filepath.Join(store, "fs")
	if err := os.Rename(folder, folder+"-away"); err != nil {
		t.Fatal(err)
	}
	unlink()
	if err := os.Rename(folder+"-away", folder); err != nil {
		t.Fatal(err)
	}
	restart()
	if _, errno := filesystem.Getattr(name); errno != syscall.ENOENT {
		t.Fatalf("a deleted file came back: %v", errno)
	}
	if err := filesystem.FoldNativeReplacements(t.Context(), nil); err != nil || len(filesystem.managedNamespace.Native) != 0 {
		t.Fatalf("%v is still remembered: %v", filesystem.managedNamespace.Native, err)
	}
}

// Folding moves a file from the native folder to the store. Whoever looks at
// that moment must find it in one of the two.
func TestFileIsNeverMissingWhileItIsFolded(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	for round := range 40 {
		id := "s" + strconv.Itoa(round)
		name := "/sessions/" + id + ".jsonl"
		target := nativePathFromRoot(native, name)
		if err := os.WriteFile(target, []byte("content\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(target)
		if err != nil {
			t.Fatal(err)
		}
		folded, missing := make(chan struct{}), make(chan string, 4)
		look := func(what string, found func() bool) {
			for {
				select {
				case <-folded:
					missing <- ""
					return
				default:
					if !found() {
						missing <- what
						return
					}
				}
			}
		}
		go look("the file", func() bool {
			_, errno := filesystem.Getattr(name)
			return errno == 0
		})
		go look("its name in the folder", func() bool {
			entries, errno := filesystem.ReadDir("/sessions")
			return errno == 0 && slices.Contains(entries, id+".jsonl")
		})
		go look("its permissions", func() bool {
			return filesystem.SetAttributes(name, SetAttrRequest{Valid: fskitproto.SetAttrMode, Mode: 0o600}) == 0
		})
		go look("its attributes", func() bool {
			_, errno := filesystem.ListXattrs(name)
			return errno == 0 || errno == syscall.ENOTSUP // Windows has none
		})
		err = filesystem.EnrollNativeFile(t.Context(), id, name, NativeFileIdentity(info), EnrollOptions{
			Prepare: func(context.Context, string, string) (*vfs.Session, io.Closer, error) {
				return mountSessionFixture(t, id, []byte("content\n")), nil, nil
			},
		})
		close(folded)
		for range 4 {
			if what := <-missing; what != "" {
				t.Errorf("round %d: %s was missing for a moment", round, what)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// A file is renamed away and back while it is folded, and another one has its
// name in between. Then the other one was folded, although nothing looks changed.
func TestAnotherFileWithTheSameNameForAMomentIsNotFolded(t *testing.T) {
	for _, replaced := range []bool{true, false} {
		t.Run(fmt.Sprintf("replaced=%t", replaced), func(t *testing.T) {
			root := t.TempDir()
			native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
			for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
				if err := os.MkdirAll(folder, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			filesystem := NewCanonical()
			filesystem.SetNativeRoot(native)
			if err := filesystem.SetManagedStore(store); err != nil {
				t.Fatal(err)
			}
			name, content, other := "/sessions/a.jsonl", []byte("the file\n"), []byte("another file\n")
			target := nativePathFromRoot(native, name)
			write := func(path string, data []byte) {
				t.Helper()
				if err := os.WriteFile(path, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rename := func(from, to string) {
				t.Helper()
				if err := os.Rename(from, to); err != nil {
					t.Fatal(err)
				}
			}
			moves := true
			prepare := func(_ context.Context, source, id string) (*vfs.Session, io.Closer, error) {
				if moves {
					rename(target, target+".away")
					write(target, other)
				}
				read, err := os.ReadFile(source)
				if err != nil {
					return nil, nil, err
				}
				if moves {
					rename(target+".away", target)
				}
				return mountSessionFixture(t, id, read), nil, nil
			}
			fold := func() error {
				info, err := os.Lstat(target)
				if err != nil {
					t.Fatal(err)
				}
				return filesystem.EnrollNativeFile(t.Context(), "first", name, NativeFileIdentity(info), EnrollOptions{Prepare: prepare})
			}
			if replaced {
				fold = func() error { return filesystem.FoldNativeReplacements(t.Context(), prepare) }
				write(target+".new", content)
				filesystem.mu.Lock()
				n := filesystem.cloneManagedNamespaceLocked()
				n.Native[name] = true
				err := filesystem.publishManagedNamespaceLocked(n)
				filesystem.mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
				rename(target+".new", target)
			} else {
				write(target, content)
			}
			check := func() {
				t.Helper()
				handle, errno := filesystem.Open(name, os.O_RDONLY)
				if errno != 0 {
					t.Fatal(errno)
				}
				defer filesystem.Release(handle)
				buffer := make([]byte, 100)
				n, errno := filesystem.Read(handle, buffer, 0)
				if errno != 0 || !bytes.Equal(buffer[:n], content) {
					t.Fatalf("the file holds %q, %v", buffer[:n], errno)
				}
			}
			if err := fold(); replaced && err != nil || !replaced && !errors.Is(err, ErrEnrollmentRejected) {
				t.Fatalf("folding while the file moves: %v", err)
			}
			check()
			if filesystem.Folded(name) {
				t.Fatal("another file was folded")
			}
			moves = false
			if err := fold(); err != nil {
				t.Fatal(err)
			}
			check()
			if !filesystem.Folded(name) {
				t.Fatal("the file was not folded afterwards")
			}
		})
	}
}

// Two changes in the same moment can leave a file with the same time. So a file
// that was changed just now is read only once a new change would show.
func TestAFileIsReadForFoldingOnlyWhenAChangeWouldShow(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	content, reads := []byte("content\n"), 0
	prepare := func(_ context.Context, source, id string) (*vfs.Session, io.Closer, error) {
		reads++
		info, err := os.Stat(source)
		if err != nil {
			return nil, nil, err
		}
		if age := time.Since(info.ModTime()); age < fileClockStep {
			t.Errorf("%s was read %v after it was changed", source, age)
		}
		return mountSessionFixture(t, id, content), nil, nil
	}
	name := "/sessions/first.jsonl"
	target := nativePathFromRoot(native, name)
	if err := os.WriteFile(target, content, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := filesystem.EnrollNativeFile(t.Context(), "first", name, NativeFileIdentity(info), EnrollOptions{Prepare: prepare}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target+".new", content, 0o600); err != nil {
		t.Fatal(err)
	}
	if errno := filesystem.Rename(name+".new", name); errno != 0 {
		t.Fatal(errno)
	}
	if err := filesystem.FoldNativeReplacements(t.Context(), prepare); err != nil {
		t.Fatal(err)
	}
	if reads != 2 {
		t.Fatalf("%d files were read, want 2", reads)
	}
}

// A folded file that the service could not load is still there. If it looked
// deleted, a program would write a new one in its place.
func TestFileThatCannotBeLoadedIsNotMissing(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	start := func() *Filesystem {
		t.Helper()
		filesystem := NewCanonical()
		filesystem.SetNativeRoot(native)
		if err := filesystem.SetManagedStore(store); err != nil {
			t.Fatal(err)
		}
		return filesystem
	}
	name, content := "/sessions/day/a.jsonl", []byte("folded\n")
	filesystem := start()
	if err := filesystem.PublishRouteBackfill(map[string]string{"a": name}, nil, true); err != nil {
		t.Fatal(err)
	}
	filesystem = start()
	if entries, errno := filesystem.ReadDir("/sessions/day"); errno != 0 || !slices.Equal(entries, []string{"a.jsonl"}) {
		t.Fatalf("the folder lists %v %v", entries, errno)
	}
	if _, errno := filesystem.Getattr(name); errno != syscall.EIO {
		t.Fatalf("lookup: %v", errno)
	}
	for _, flags := range []int{os.O_RDONLY, os.O_WRONLY | os.O_CREATE, os.O_WRONLY | os.O_CREATE | os.O_EXCL} {
		if _, errno := filesystem.Open(name, flags); errno != syscall.EIO {
			t.Fatalf("open with %#x: %v", flags, errno)
		}
	}
	if errno := filesystem.Rmdir("/sessions/day"); errno != syscall.ENOTEMPTY {
		t.Fatalf("its folder could be removed: %v", errno)
	}
	if _, errno := filesystem.Open("/sessions/b.jsonl", os.O_RDWR|os.O_CREATE); errno != 0 {
		t.Fatalf("other names are affected: %v", errno)
	}
	if err := filesystem.UpsertSessionAt("a", name, mountSessionFixture(t, "a", content)); err != nil {
		t.Fatal(err)
	}
	if attribute, errno := filesystem.Getattr(name); errno != 0 || attribute.Size != int64(len(content)) {
		t.Fatalf("after loading: %+v %v", attribute, errno)
	}
}

// Whoever has a folded file open for reading goes on in the ordinary file that
// takes its place, also when both happen at the same moment.
func TestOpenFileIsUnfolded(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(native)
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	for round := range 50 {
		id := fmt.Sprintf("s%d", round)
		name, renamed := "/sessions/"+id+".jsonl", "/sessions/"+id+"-renamed.jsonl"
		target := filepath.Join(native, "sessions", id+".jsonl")
		if err := filesystem.AddSessionAt(id, name, mountSessionFixture(t, id, []byte("one\n"))); err != nil {
			t.Fatal(err)
		}
		before, errno := filesystem.Open(name, os.O_RDONLY)
		if errno != 0 {
			t.Fatal(errno)
		}
		meanwhile := make(chan uint64)
		go func() {
			handle, errno := filesystem.Open(name, os.O_RDONLY)
			if errno != 0 {
				t.Errorf("open while it is unfolded: %v", errno)
			}
			meanwhile <- handle
		}()
		if err := filesystem.RemoveSessionWithCommit(id, func() error { return os.WriteFile(target, []byte("one\n"), 0o600) }); err != nil {
			t.Fatal(err)
		}
		if err := filesystem.ForgetManagedName(id); err != nil {
			t.Fatal(err)
		}
		handles := []uint64{before, <-meanwhile}
		if errno := filesystem.Rename(name, renamed); errno != 0 {
			t.Fatal(errno)
		}
		writer, errno := filesystem.Open(renamed, os.O_WRONLY)
		if errno != 0 {
			t.Fatal(errno)
		}
		if _, errno := filesystem.Write(writer, []byte("two\n"), 4); errno != 0 {
			t.Fatal(errno)
		}
		for index, handle := range handles {
			got := make([]byte, 16)
			if n, errno := filesystem.Read(handle, got, 0); errno != 0 || string(got[:n]) != "one\ntwo\n" {
				t.Fatalf("round %d: open file %d reads %q %v", round, index, got[:n], errno)
			}
			if at, errno := filesystem.HandlePath(handle); errno != 0 || at != renamed {
				t.Fatalf("open file %d is at %q %v", index, at, errno)
			}
			if errno := filesystem.Fsync(handle); errno != 0 {
				t.Fatal(errno)
			}
		}
		for _, handle := range append(handles, writer) {
			if errno := filesystem.Release(handle); errno != 0 {
				t.Fatal(errno)
			}
		}
	}
	if len(filesystem.handles) != 0 {
		t.Fatalf("%d open files are left", len(filesystem.handles))
	}
}

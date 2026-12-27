package vfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/dirsync"
	"github.com/jstar0/codexfold/internal/fold"
)

const (
	crashRootVariable = "CODEXFOLD_TEST_CRASH_ROOT"
	crashAtVariable   = "CODEXFOLD_TEST_CRASH_AT"
	crashExitCode     = 77
)

const crashTestRoute = "/sessions/2026/07/25/session.jsonl"

// crashTestActions change a folded file in one way each. after is what the file
// can hold once it has begun, besides what it held before.
var crashTestActions = []struct {
	name  string
	do    func(t *testing.T, session *Session, old []byte)
	after func(old []byte) [][]byte
}{
	{
		"append",
		func(t *testing.T, session *Session, old []byte) { writeAndClose(t, session, "more\n", int64(len(old))) },
		func(old []byte) [][]byte { return [][]byte{append(old, "more\n"...)} },
	},
	{
		"overwrite",
		func(t *testing.T, session *Session, old []byte) { writeAndClose(t, session, "XYZ", 3) },
		func(old []byte) [][]byte { return [][]byte{overwritten(old, 3, "XYZ")} },
	},
	{
		"append, then overwrite",
		func(t *testing.T, session *Session, old []byte) {
			writeAndClose(t, session, "more\n", int64(len(old)))
			writeAndClose(t, session, "XYZ", 3)
		},
		func(old []byte) [][]byte {
			appended := append(old, "more\n"...)
			return [][]byte{appended, overwritten(appended, 3, "XYZ")}
		},
	},
	{
		"overwrite, then append",
		func(t *testing.T, session *Session, old []byte) {
			writeAndClose(t, session, "XYZ", 3)
			writeAndClose(t, session, "more\n", int64(len(old)))
		},
		func(old []byte) [][]byte {
			changed := overwritten(old, 3, "XYZ")
			return [][]byte{changed, append(changed, "more\n"...)}
		},
	},
	{
		"remove the original",
		func(t *testing.T, session *Session, _ []byte) {
			writeAndClose(t, session, "XYZ", 3)
			writer, err := session.OpenWriter()
			if err != nil {
				t.Fatal(err)
			}
			visible, err := session.MaterializeCurrent(t.Context(), NativeRetirementProofPath(session.directory), false)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(visible.Path); err != nil {
				t.Fatal(err)
			}
			if _, err := session.RetireNativeSnapshot(session.State().NativeSnapshot, visible); err != nil {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
		},
		func(old []byte) [][]byte { return [][]byte{overwritten(old, 3, "XYZ")} },
	},
	{
		"delete while a program still writes",
		func(t *testing.T, session *Session, old []byte) {
			writer, err := session.OpenWriter()
			if err != nil {
				t.Fatal(err)
			}
			store := filepath.Dir(filepath.Dir(filepath.Dir(session.directory)))
			if _, err := writer.WriteAt(t.Context(), []byte("more\n"), int64(len(old))); err != nil {
				t.Fatal(err)
			}
			tombstone, err := PublishSessionDeletion(store, session.State(), crashTestRoute)
			if err != nil {
				t.Fatal(err)
			}
			for _, at := range []int64{int64(len(old)) + 5, 3, 1} {
				if _, err := writer.WriteAt(t.Context(), []byte("late"), at); err != nil {
					t.Fatal(err)
				}
				if err := writer.Sync(); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			if done, err := AdvanceSessionDeletion(store, tombstone); err != nil || !done {
				t.Fatal(done, err)
			}
		},
		func(old []byte) [][]byte { return [][]byte{append(old, "more\n"...)} },
	},
}

// Whatever moment CodexFold is killed at, the file reads back as it was before
// or after the change, can be changed again, and can be deleted without leaving
// anything behind.
func TestEveryCrashLeavesAFileThatCanBeReadChangedAndDeleted(t *testing.T) {
	root := os.Getenv(crashRootVariable)
	for _, action := range crashTestActions {
		t.Run(action.name, func(t *testing.T) {
			if root != "" {
				changeAndCrash(t, root, action.do)
				return
			}
			t.Parallel()
			_, _, old := sessionFixture(t, t.TempDir())
			old = slices.Clip(old)
			states := append(action.after(old), old)
			moments := crashAt(t, t.TempDir(), 0)
			if moments == 0 {
				t.Fatal("nothing was written")
			}
			// The files are handled in the same way on every system. Where
			// starting a program is slow, a part of the moments has to do.
			every := 1
			if runtime.GOOS != "linux" && os.Getenv("CODEXFOLD_TEST_EVERY_CRASH") == "" {
				every = 10
			}
			for moment := 1; moment <= moments; moment += every {
				for _, change := range []bool{false, true} {
					t.Run(fmt.Sprintf("%d of %d, change %t", moment, moments, change), func(t *testing.T) {
						t.Parallel()
						root := t.TempDir()
						crashAt(t, root, moment)
						if err := goOnAfterCrash(t, root, states, change); err != nil {
							t.Error(err)
						}
					})
				}
			}
		})
	}
}

// crashAt does the action of the current subtest in a program of its own, which
// ends without any cleaning up at the given moment. Moment 0 never comes: the
// action is finished, and the number of moments is returned.
func crashAt(t *testing.T, root string, moment int) int {
	t.Helper()
	name := strings.Split(t.Name(), "/")
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+name[0]+"$/^"+regexp.QuoteMeta(name[1])+"$", "-test.v")
	command.Env = append(os.Environ(), crashRootVariable+"="+root, crashAtVariable+"="+strconv.Itoa(moment))
	output, err := command.CombinedOutput()
	if moment > 0 {
		if command.ProcessState == nil || command.ProcessState.ExitCode() != crashExitCode {
			t.Fatalf("did not crash at moment %d: %v\n%s", moment, err, output)
		}
		return 0
	}
	_, count, found := strings.Cut(string(output), "moments: ")
	moments, parseErr := strconv.Atoi(strings.TrimSpace(strings.SplitN(count, "\n", 2)[0]))
	if err != nil || !found || parseErr != nil {
		t.Fatalf("%v\n%s", err, output)
	}
	return moments
}

func changeAndCrash(t *testing.T, root string, do func(*testing.T, *Session, []byte)) {
	at, err := strconv.Atoi(os.Getenv(crashAtVariable))
	if err != nil {
		t.Fatal(err)
	}
	manifest, reader, old := sessionFixture(t, root)
	snapshot := NativeFile{Path: filepath.Join(root, "fs", "snapshots", manifest.Session.ID, "native.jsonl"), Bytes: manifest.Source.Bytes, SHA256: manifest.Source.SHA256}
	if err := errors.Join(os.MkdirAll(filepath.Dir(snapshot.Path), 0o700), os.Rename(manifest.Session.RolloutPath, snapshot.Path)); err != nil {
		t.Fatal(err)
	}
	session, err := OpenSession(t.Context(), SessionOptions{Root: root, ManifestPath: fold.ManifestPath(root, manifest.Session.ID), Manifest: manifest, Reader: reader, NativeSnapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	moment := 0
	stop := dirsync.Watch(func() {
		if moment++; moment == at {
			os.Exit(crashExitCode)
		}
	})
	do(t, session, slices.Clip(old))
	stop()
	fmt.Printf("moments: %d\n", moment)
}

func goOnAfterCrash(t *testing.T, root string, states [][]byte, change bool) error {
	manifest, reader, _ := sessionFixture(t, t.TempDir())
	id := manifest.Session.ID
	tombstone, err := LoadSessionDeletion(root, id)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err != nil {
		state, err := LoadSessionState(filepath.Join(root, "fs", "sessions", id, "state.json"))
		if err != nil {
			return fmt.Errorf("load: %w", err)
		}
		manifest, err := fold.LoadManifestPath(state.ManifestPath)
		if err != nil {
			return err
		}
		session, err := OpenSession(t.Context(), SessionOptions{Root: root, ManifestPath: state.ManifestPath, Manifest: manifest, Reader: reader, NativeSnapshot: state.NativeSnapshot})
		if err != nil {
			return fmt.Errorf("open: %w", err)
		}
		handle, err := session.OpenReader()
		if err != nil {
			return fmt.Errorf("open for reading: %w", err)
		}
		content := readHandle(t, handle)
		if err := handle.Close(); err != nil {
			return err
		}
		if !slices.ContainsFunc(states, func(state []byte) bool { return bytes.Equal(state, content) }) {
			return fmt.Errorf("reads back %q, which it never was", content)
		}
		if change {
			writeAndClose(t, session, "again", 1)
		}
		if tombstone, err = PublishSessionDeletion(root, session.State(), crashTestRoute); err != nil {
			return fmt.Errorf("delete: %w", err)
		}
	}
	if done, err := AdvanceSessionDeletion(root, tombstone); err != nil || !done {
		return fmt.Errorf("clear away: done=%t %w", done, err)
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		switch parts := strings.Split(filepath.ToSlash(relative), "/"); {
		case parts[0] == "manifests",
			parts[0] == "fs" && parts[1] != "deletions" && parts[1] != "deletion-purges" && parts[1] != "native-retirements" && !strings.HasPrefix(entry.Name(), initialSessionStagingPrefix):
			return fmt.Errorf("still there after it was deleted: %s", relative)
		}
		return nil
	})
}

func overwritten(old []byte, at int, patch string) []byte {
	changed := bytes.Clone(old)
	copy(changed[at:], patch)
	return slices.Clip(changed)
}

func writeAndClose(t *testing.T, session *Session, data string, at int64) {
	t.Helper()
	writer, err := session.OpenWriter()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteAt(context.Background(), []byte(data), at); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(writer.Sync(), writer.Close()); err != nil {
		t.Fatal(err)
	}
}

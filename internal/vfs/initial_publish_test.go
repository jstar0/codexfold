package vfs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
)

// stagedPublication is a first publication that stopped right before its
// directory got the final name.
func stagedPublication(t *testing.T) (string, fold.Manifest, memoryReader, string) {
	t.Helper()
	root := t.TempDir()
	manifest, reader, _ := sessionFixture(t, root)
	parent := filepath.Join(root, "fs", "sessions")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(parent, initialSessionStagingNamePrefix(manifest.Session.ID)+"cut")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	delta := filepath.Join(staging, "delta.jsonl")
	if err := os.WriteFile(delta, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	identity, err := captureRegularFileIdentity(fold.ManifestPath(root, manifest.Session.ID))
	if err != nil {
		t.Fatal(err)
	}
	final := filepath.Join(parent, manifest.Session.ID)
	state := SessionState{
		Version: sessionStateVersion, SessionID: manifest.Session.ID, Generation: 1,
		ManifestPath: fold.ManifestPath(root, manifest.Session.ID), ManifestSHA256: identity.SHA256,
		BaseBytes: manifest.Source.Bytes, BaseSHA256: manifest.Source.SHA256, DeltaPath: filepath.Join(final, "delta.jsonl"),
		NativeSnapshot: NativeFile{Path: manifest.Session.RolloutPath, Bytes: manifest.Source.Bytes, SHA256: manifest.Source.SHA256},
	}
	if err := publishInitialSessionState(filepath.Join(staging, "state.json"), state, final, delta); err != nil {
		t.Fatal(err)
	}
	return root, manifest, reader, staging
}

func TestAPublicationCutOffAnywhereIsRemoved(t *testing.T) {
	remove := func(t *testing.T, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, cut := range map[string]func(t *testing.T, staging string){
		"before the final name": func(*testing.T, string) {},
		"before the state":      func(t *testing.T, staging string) { remove(t, filepath.Join(staging, "state.json")) },
		"before the catalog": func(t *testing.T, staging string) {
			remove(t, filepath.Join(staging, "state.json"))
			if err := os.Rename(filepath.Join(staging, stateCatalogFilename), filepath.Join(staging, ".state-catalog-1.tmp")); err != nil {
				t.Fatal(err)
			}
		},
		"half a checkpoint": func(t *testing.T, staging string) {
			remove(t, filepath.Join(staging, "state.json"), filepath.Join(staging, stateCatalogFilename))
			checkpoints, err := filepath.Glob(filepath.Join(staging, stateGenerationsDirectoryName, "*"))
			if err != nil || len(checkpoints) != 1 {
				t.Fatalf("checkpoints = %v, %v", checkpoints, err)
			}
			remove(t, checkpoints[0])
			if err := os.WriteFile(filepath.Join(staging, stateGenerationsDirectoryName, ".state-checkpoint-1.tmp"), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, manifest, reader, staging := stagedPublication(t)
			cut(t, staging)
			if _, issues, err := DiscoverSessionStatesDetailedReadOnly(root); err != nil || len(issues) != 1 || issues[0].Kind != SessionStateIssueStaging {
				t.Fatalf("before: issues = %v, err = %v", issues, err)
			}
			if removed, err := RemoveInterruptedInitialSession(root, manifest.Session.ID); err != nil || !removed {
				t.Fatalf("removed = %t, err = %v", removed, err)
			}
			if _, issues, err := DiscoverSessionStatesDetailedReadOnly(root); err != nil || len(issues) != 0 {
				t.Fatalf("after: issues = %v, err = %v", issues, err)
			}
			openFixtureSession(t, root, manifest, reader, nil)
		})
	}
}

func TestAnUnfinishedPublicationIsKeptWhenItMayHoldSomething(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, root, id, staging string){
		"bytes in the delta": func(t *testing.T, _, _, staging string) {
			if err := os.WriteFile(filepath.Join(staging, "delta.jsonl"), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"an unknown file": func(t *testing.T, _, _, staging string) {
			if err := os.WriteFile(filepath.Join(staging, "notes.txt"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"an unknown folder": func(t *testing.T, _, _, staging string) {
			if err := os.Mkdir(filepath.Join(staging, stateGenerationsDirectoryName, "more"), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"still running": func(t *testing.T, root, id, _ string) {
			lease, err := acquireWriterLease(filepath.Join(root, "fs", "sessions", initialSessionLockName(id)))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = unlockWriterFile(lease)
				_ = lease.Close()
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, manifest, _, staging := stagedPublication(t)
			change(t, root, manifest.Session.ID, staging)
			if removed, err := RemoveInterruptedInitialSession(root, manifest.Session.ID); err != nil || removed {
				t.Fatalf("removed = %t, err = %v", removed, err)
			}
			if _, err := os.Lstat(filepath.Join(staging, "delta.jsonl")); errors.Is(err, fs.ErrNotExist) || err != nil {
				t.Fatalf("the unfinished publication is gone: %v", err)
			}
		})
	}
}

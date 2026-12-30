package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanConcurrentCollectionRefusesStaleList(t *testing.T) {
	for _, stage := range []string{"before-list", "before-walk"} {
		for _, destination := range []string{"retired", "unrelated"} {
			for _, mode := range []string{"delta", "backing"} {
				t.Run(stage+"/"+destination+"/"+mode, func(t *testing.T) {
					ctx := t.Context()
					store := t.TempDir()
					const id = "file-abc"
					manifest := writeJSONFile(t, filepath.Join(store, "manifests", id+".json"), manifestFixture(id, "", 64))
					active := filepath.Join(store, "fs", "sessions", id)
					delta := writeSizedFile(t, filepath.Join(active, "delta.jsonl"), 13)
					backing := ""
					if mode == "backing" {
						backing = writeSizedFile(t, filepath.Join(active, "backing-00000000000000000002.jsonl"), 44)
					}
					original := writeSizedFile(t, filepath.Join(t.TempDir(), "original"), 64)
					state := writeJSONFile(t, filepath.Join(active, "state.json"), stateFixture(t, id, manifest, 64, delta, backing, original))
					target := filepath.Join(store, "fs", destination, id+"-123")
					if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
						t.Fatal(err)
					}
					now := time.Unix(5_000_000, 0)
					temporary := writeSizedFile(t, filepath.Join(store, ".backing-proved.tmp"), 23)
					setModTime(t, temporary, now.Add(-2*time.Hour))
					read := func(path string) []byte {
						t.Helper()
						data, err := os.ReadFile(path)
						if err != nil {
							t.Fatal(err)
						}
						return data
					}
					saved := map[string][]byte{}
					for _, path := range []string{manifest, original, temporary, delta, backing, state} {
						if path != "" {
							saved[path] = read(path)
						}
					}
					dry := GCOptions{StoreDir: store, Now: func() time.Time { return now }}
					eligible, err := Collect(ctx, dry)
					if err != nil || len(eligible.Candidates) != 1 || eligible.Candidates[0].Path != temporary {
						t.Fatalf("fixture discovery: %v %v", eligible.Candidates, err)
					}
					opts := dry
					opts.Apply = true
					moved := false
					opts.benchObserve = func(phase, path string) {
						if phase != stage || (phase == "before-walk" && path != active) {
							return
						}
						if moved {
							t.Fatal("second move attempted")
						}
						if err := os.Rename(active, target); err != nil {
							t.Fatal(err)
						}
						moved = true
					}
					opts.BeforeRemove = func(GCCandidate) error { t.Fatal("entered removal on stale list"); return nil }
					opts.AuthorizeExactRemoval = func(context.Context, GCCandidate) (ExactRemovalGuard, error) {
						t.Fatal("entered authorization on stale list")
						return nil, nil
					}
					result, err := Collect(ctx, opts)
					if !moved || !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrManagedSessionBusy) != (destination == "retired") || result.RemovedCount != 0 || len(result.Candidates) != 0 {
						t.Fatalf("moved %v, candidates %d, removed %d, error %v", moved, len(result.Candidates), result.RemovedCount, err)
					}
					var pathErr *os.PathError
					if !errors.As(err, &pathErr) || pathErr.Path != active {
						t.Fatal("the original path error was lost")
					}
					if _, err := Scan(ctx, Options{StoreDir: store}); err != nil {
						t.Fatal(err)
					}
					after, err := Collect(ctx, dry)
					if err != nil || len(after.Candidates) != 1 || after.Candidates[0] != eligible.Candidates[0] {
						t.Fatalf("fresh list: %v, %v", after.Candidates, err)
					}
					for path, want := range saved {
						if filepath.Dir(path) == active {
							path = filepath.Join(target, filepath.Base(path))
						}
						if !bytes.Equal(read(path), want) {
							t.Fatalf("changed bytes %s", path)
						}
					}
					t.Logf("apply stopped before authorization, busy=%v, files=%d, fresh inventory and candidate match", destination == "retired", len(saved))
				})
			}
		}
	}
}

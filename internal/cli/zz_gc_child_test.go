package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/storage"
)

// Boot only the actual pack commands required for the synthetic store. Ask the
// parent to do the move so that no test store paths are selected in the child.
func runCollectionOverlapChild(args []string) {
	if len(args) < 4 || args[0] != "pack" || enrollmentStoreArgument(args) == "" || enrollmentStoreArgument(args) != os.Getenv("BENCH_FIXTURE_STORE") {
		os.Exit(13)
	}
	switch args[1] {
	case "build", "doctor", "retire-loose", "collect":
	default:
		os.Exit(14)
	}
	if rendezvous := os.Getenv("BENCH_RENDEZVOUS"); rendezvous != "" && args[1] == "collect" {
		storage.BenchAfterInventory = func() error {
			if err := os.WriteFile(filepath.Join(rendezvous, "ready"), nil, 0600); err != nil {
				return err
			}
			for until := time.Now().Add(20 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(rendezvous, "resume")); err == nil {
					return nil
				}
			}
			return errors.New("parent did not finish moving the synthetic session")
		}
	}
	cmd := NewRootCommand()
	cmd.SetArgs(args)
	if err := cmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestEnrollmentDaemonCommitsCollectionOverlapChild(t *testing.T) {
	for _, destination := range []string{"retired", "unrelated"} {
		for _, retire := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/retire=%t", destination, retire), func(t *testing.T) {
				realGC := runEnrollmentStorageGC
				realCommand := runEnrollmentCommand
				g := newGatedMaintenance(t)
				runEnrollmentCommand = realCommand
				rendezvous := t.TempDir()
				t.Setenv("CODEX_HOME", g.home)
				t.Setenv("BENCH_FIXTURE_STORE", g.store)
				t.Setenv("BENCH_RENDEZVOUS", rendezvous)
				t.Setenv(childTestEnvironment, "collection-overlap")
				active := filepath.Dir(g.state)
				target := filepath.Join(g.store, "fs", destination, filepath.Base(active)+"-123")
				read := func(path string) []byte {
					t.Helper()
					data, err := os.ReadFile(path)
					if err != nil {
						t.Fatal(err)
					}
					return data
				}
				var before []byte
				ctx, cancel := context.WithTimeout(withBackgroundWork(t.Context()), 40*time.Second)
				defer cancel()
				want := []byte("{\"text\":\"made up\"}\n")
				id := filepath.Base(active)
				loose := fold.NewObjectStore(g.store).ObjectPath(fmt.Sprintf("%x", sha256.Sum256(want)))
				checkPacked := func(when string) {
					t.Helper()
					directory := t.TempDir()
					// The maintenance pass retires loose copies before calling GC.
					// Exercise the CLI's actual resolver and verify the whole pack.
					doctor, err := pack.Doctor(ctx, g.store)
					if err != nil || doctor.Err() != nil || doctor.VerifiedManifestCount != 2 || doctor.VerifiedCount != doctor.ObjectCount || doctor.ObjectCount < 2 {
						t.Fatalf("%s: unexpected pack result: %v / %v counts %d %d %d", when, err, doctor.Err(), doctor.VerifiedManifestCount, doctor.VerifiedCount, doctor.ObjectCount)
					}
					output := filepath.Join(directory, "restored")
					result, err := unfoldFromStore(ctx, g.store, id, fold.UnfoldOptions{TargetPath: output})
					if err != nil || !result.Verified || !bytes.Equal(read(output), want) {
						t.Fatalf("%s: normal materialization verification failed %v", when, err)
					}
					t.Logf("%s: pack issues=0 verified manifests=%d objects=%d, CLI verified all %d bytes", when, doctor.VerifiedManifestCount, doctor.VerifiedCount, len(want))
					// Keep the exact failing loose-only call as a negative control.
					if _, err := os.Stat(loose); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("%s: unexpected loose stat: %v", when, err)
					}
					var pathErr *os.PathError
					_, err = fold.Unfold(ctx, g.store, id, filepath.Join(directory, "loose-only"), false)
					if !errors.Is(err, os.ErrNotExist) || !errors.As(err, &pathErr) || pathErr.Path != loose {
						t.Fatalf("%s: unexpected loose-only reader result %v", when, err)
					}
					t.Logf("%s: loose-only call failed on the exact retired object", when)
				}
				runEnrollmentStorageGC = func(ctx context.Context, store string) (storage.StorageGCResult, error) {
					type response struct {
						r   storage.StorageGCResult
						err error
					}
					done := make(chan response, 1)
					go func() { res, err := realGC(ctx, store); done <- response{res, err} }()
					for {
						if _, err := os.Stat(filepath.Join(rendezvous, "ready")); err == nil {
							break
						}
						select {
						case res := <-done:
							t.Fatalf("child finished before inventory: %v", res.err)
						case <-ctx.Done():
							t.Fatal(ctx.Err())
						case <-time.After(10 * time.Millisecond):
						}
					}
					checkPacked("before directory move")
					before = read(g.state)
					if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(active, target); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(rendezvous, "resume"), nil, 0600); err != nil {
						t.Fatal(err)
					}
					res := <-done
					if res.err == nil || !strings.Contains(res.err.Error(), active) || errors.Is(res.err, storage.ErrManagedSessionBusy) || isManagedSessionBusy(res.err) != (destination == "retired") {
						t.Fatalf("wrong result across process boundary: %v", res.err)
					}
					t.Logf("child returned original path in text, busy=%v", isManagedSessionBusy(res.err))
					return res.r, res.err
				}
				result, err := runEnrollmentMaintenanceWithProgress(ctx, g.home, g.store, 1, retire, true, nil)
				t.Logf("actual maintenance: retired=%d deferred=%d busy=%v", result.NativeRetired, result.NativeDeferred, result.ReclaimDeferred)
				if (retire && (result.NativeRetired != 1 || result.NativeDeferred != 0)) || (!retire && (result.NativeRetired != 0 || result.NativeDeferred != 1)) {
					t.Fatalf("unexpected retirement result: %v", err)
				}
				if destination == "retired" {
					if err != nil || !result.ReclaimDeferred {
						t.Fatalf("expected defer, got %v %v", result.ReclaimDeferred, err)
					}
					// A full batch only permits the shortcut after all originals retired.
					full := FSEnrollmentApplyResult{Apply: enroll.ApplyResult{Applied: 1}, Maintenance: result, Plan: enroll.Plan{Decisions: []enroll.Decision{{Reasons: []enroll.Reason{enroll.ReasonBatchLimit}}}}}
					pause, cleanup := enrollmentBacklogPause(full, false, time.Second, 5*time.Minute)
					if cleanup != retire || (retire && pause != 5*time.Second) || (!retire && pause != 5*time.Minute) {
						t.Fatalf("busy batch: %v %v", pause, cleanup)
					}
					t.Logf("service deferred, full-batch pause=%v cleanup-only=%v", pause, cleanup)
				} else {
					if err == nil || result.ReclaimDeferred || !strings.Contains(err.Error(), active) {
						t.Fatalf("missing session was not reported: %v", err)
					}
					t.Log("service surfaced original missing-directory failure")
				}
				if !bytes.Equal(before, read(filepath.Join(target, "state.json"))) {
					t.Fatal("moved session changed")
				}
				if destination == "retired" {
					t.Setenv("BENCH_RENDEZVOUS", "")
					fresh, err := realGC(ctx, g.store)
					if err != nil {
						t.Fatalf("fresh pass %v %v", fresh.RemovedCount, err)
					}
					if !bytes.Equal(before, read(filepath.Join(target, "state.json"))) {
						t.Fatal("fresh pass changed the moved session")
					}
					t.Logf("fresh collect child succeeded with identical state, removals=%d", fresh.RemovedCount)
				}
				checkPacked("after child exit")
			})
		}
	}
}

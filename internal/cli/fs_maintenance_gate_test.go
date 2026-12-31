package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

// gatedMaintenance is a store with one folded session, and a clock.
type gatedMaintenance struct {
	t       *testing.T
	home    string
	store   string
	state   string
	now     time.Time
	passes  int
	managed int
}

func newGatedMaintenance(t *testing.T) *gatedMaintenance {
	t.Helper()
	filesystem, home, store, route, native := daemonEnrollmentFixtureWithPack(t, []byte("{\"text\":\"made up\"}\n"), true)
	id := writeEnrollmentRequestForTest(t, store, route, native)
	if err := processEnrollmentRequests(context.Background(), filesystem, home, store); err != nil {
		t.Fatal(err)
	}
	result := readEnrollmentResultForTest(t, store, id)
	if strings.Contains(result.Error, "unavailable on this platform") {
		t.Skip(result.Error) // folding while the service runs needs it
	}
	if !result.Committed {
		t.Fatalf("not folded: %+v", result)
	}
	g := &gatedMaintenance{t: t, home: home, store: store, now: time.Now(), state: filepath.Join(store, "fs", "sessions", id, "state.json")}
	gate := maintenanceGateFor(store)
	gate.now = func() time.Time { return g.now }
	discover := discoverEnrollmentSessionStates
	discoverEnrollmentSessionStates = func(store string) ([]vfs.SessionState, error) {
		g.passes++
		return discover(store)
	}
	previousCommand, previousGC := runEnrollmentCommand, runEnrollmentStorageGC
	runEnrollmentCommand = func(context.Context, []string) error { return nil }
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) { return storage.StorageGCResult{}, nil }
	t.Cleanup(func() {
		discoverEnrollmentSessionStates, runEnrollmentCommand, runEnrollmentStorageGC = discover, previousCommand, previousGC
	})
	return g
}

// age moves every change so far out of the margin in which the file system's
// times cannot be trusted.
func (g *gatedMaintenance) age() {
	g.t.Helper()
	past := g.now.Add(-time.Minute)
	if err := filepath.WalkDir(g.store, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(path, past, past)
	}); err != nil {
		g.t.Fatal(err)
	}
}

func (g *gatedMaintenance) run(wantPass bool) error {
	g.t.Helper()
	before := g.passes
	_, err := runGatedMaintenance(context.Background(), g.home, g.store, 0, true, false, func(_, _, managed int) { g.managed = managed })
	if ran := g.passes != before; ran != wantPass {
		g.t.Fatalf("a full pass ran: %t, want %t (error %v)", ran, wantPass, err)
	}
	if err == nil && g.managed != 1 {
		g.t.Fatalf("reported %d folded files, want 1", g.managed)
	}
	return err
}

func (g *gatedMaintenance) settle() {
	g.t.Helper()
	g.age()
	if err := g.run(true); err != nil {
		g.t.Fatal(err)
	}
	if err := g.run(false); err != nil {
		g.t.Fatal(err)
	}
}

func TestMaintenanceIsLeftOutOnlyWhileNothingChanged(t *testing.T) {
	currentPack := func(g *gatedMaintenance) string {
		name, err := os.ReadFile(filepath.Join(g.store, "packs", "CURRENT"))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(g.store, "packs", string(name[:len(name)-1]))
	}
	write := func(t *testing.T, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, change := range map[string]func(t *testing.T, g *gatedMaintenance){
		"a loose object": func(t *testing.T, g *gatedMaintenance) { write(t, filepath.Join(g.store, "objects", "ab", "abcd.zst")) },
		"a nested manifest": func(t *testing.T, g *gatedMaintenance) {
			write(t, filepath.Join(g.store, "manifests", "codex-zst", "x.txt"))
		},
		"a retirement request": func(t *testing.T, g *gatedMaintenance) {
			write(t, filepath.Join(filepath.Dir(g.state), "retire.request.json"))
		},
		"another pack":        func(t *testing.T, g *gatedMaintenance) { write(t, filepath.Join(g.store, "packs", "gen-other", "x")) },
		"a touched pack file": func(t *testing.T, g *gatedMaintenance) { touchOneFile(t, currentPack(g)) },
		"a removed pack file": func(t *testing.T, g *gatedMaintenance) { removeOneFile(t, currentPack(g)) },
		"the safety interval": func(t *testing.T, g *gatedMaintenance) { g.now = g.now.Add(enrollmentMaintenanceSafetyInterval) },
	} {
		t.Run(name, func(t *testing.T) {
			g := newGatedMaintenance(t)
			g.settle()
			change(t, g)
			_ = g.run(true)
		})
	}
}

func oneFileOf(t *testing.T, directory string) string {
	t.Helper()
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			return filepath.Join(directory, entry.Name())
		}
	}
	t.Fatalf("no file in %s", directory)
	return ""
}

func touchOneFile(t *testing.T, directory string) {
	t.Helper()
	if err := os.Chtimes(oneFileOf(t, directory), time.Now(), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func removeOneFile(t *testing.T, directory string) {
	t.Helper()
	if err := os.Remove(oneFileOf(t, directory)); err != nil {
		t.Fatal(err)
	}
}

// damageSession damages the copies too: one damaged copy alone is repaired from
// the others.
func damageSession(t *testing.T, g *gatedMaintenance) {
	t.Helper()
	if err := filepath.WalkDir(filepath.Dir(g.state), func(path string, entry fs.DirEntry, err error) error {
		if err != nil || filepath.Ext(path) != ".json" {
			return err
		}
		return os.WriteFile(path, []byte("{"), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
}

// Damage must not hide behind a pass that is left out: what changed the file
// shows at the next check, and what left no trace shows at the safety interval.
func TestMaintenanceStillReportsADamagedSession(t *testing.T) {
	t.Run("replaced", func(t *testing.T) {
		g := newGatedMaintenance(t)
		g.settle()
		damageSession(t, g)
		if err := os.Rename(g.state, g.state+".new"); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(g.state+".new", g.state); err != nil {
			t.Fatal(err)
		}
		if err := g.run(true); err == nil {
			t.Fatal("a damaged session was not reported")
		}
		// Reported again every time until it is repaired.
		g.age()
		if err := g.run(true); err == nil {
			t.Fatal("a damaged session was reported only once")
		}
	})
	t.Run("without a trace", func(t *testing.T) {
		g := newGatedMaintenance(t)
		g.settle()
		damageSession(t, g)
		g.age()
		g.now = g.now.Add(enrollmentMaintenanceSafetyInterval)
		if err := g.run(true); err == nil {
			t.Fatal("a damaged session was not reported")
		}
	})
}

func TestMaintenanceIsNotLeftOutAfterAnUnfinishedPass(t *testing.T) {
	for name, refuse := range map[string]error{"failed": errors.New("no"), "deferred": storage.ErrManagedSessionBusy} {
		t.Run(name, func(t *testing.T) {
			g := newGatedMaintenance(t)
			g.age()
			runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
				return storage.StorageGCResult{}, refuse
			}
			_ = g.run(true)
			_ = g.run(true)
		})
	}
}

// An old pack that is still read, or that is too old to be removed, is no reason
// to look through the store again and again. Once its reader lets go, only the
// collection runs.
func TestAnOldPackDoesNotKeepTheServiceBusy(t *testing.T) {
	g := newGatedMaintenance(t)
	collections := 0
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		collections++
		return storage.StorageGCResult{}, nil
	}
	old := filepath.Join(g.store, "packs", "gen-old")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	quiet := func(what string, want int) {
		t.Helper()
		before := collections
		if err := g.run(false); err != nil {
			t.Fatal(err)
		}
		if got := collections - before; got != want {
			t.Fatalf("%s: %d collections, want %d", what, got, want)
		}
	}
	g.settle()
	quiet("a pack without a publication record", 0)

	if err := os.WriteFile(filepath.Join(old, "published.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	lease, err := storage.AcquireReadLease(filepath.Join(old, "leases"))
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	g.settle()
	quiet("a pack that is read", 0)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	quiet("a pack that was let go", 1)

	refused := errors.New("no")
	runEnrollmentStorageGC = func(context.Context, string) (storage.StorageGCResult, error) {
		return storage.StorageGCResult{}, refused
	}
	if err := g.run(false); !errors.Is(err, refused) {
		t.Fatalf("a failed collection was not reported: %v", err)
	}
}

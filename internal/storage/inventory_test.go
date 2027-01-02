package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestScanClassifiesManagedStorageAndDeduplicatesHardLinks(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	nativeRoot := filepath.Join(root, "native")

	nativeA := writeSizedFile(t, filepath.Join(nativeRoot, "managed-a.jsonl"), 13)
	nativeB := writeSizedFile(t, filepath.Join(nativeRoot, "managed-b.jsonl"), 20)
	nativeC := writeSizedFile(t, filepath.Join(nativeRoot, "archived.jsonl"), 50)

	manifestA := filepath.Join(store, "manifests", "managed-a.json")
	manifestB := filepath.Join(store, "manifests", "managed-b.json")
	manifestC := filepath.Join(store, "manifests", "archived.json")
	writeJSONFile(t, manifestA, manifestFixture("managed-a", nativeA, 100))
	writeJSONFile(t, manifestB, manifestFixture("managed-b", nativeB, 20))
	writeJSONFile(t, manifestC, manifestFixture("archived", nativeC, 50))

	writeSizedFile(t, filepath.Join(store, "objects", "aa", "aaaaaaaa.zst"), 3)
	writeSizedFile(t, filepath.Join(store, "packs", "gen-current", "pack-000001.pack"), 4)
	writeSizedFile(t, filepath.Join(store, "packs", "gen-current", "index.json"), 2)
	writeSizedFile(t, filepath.Join(store, "packs", "gen-old", "pack-000001.pack"), 5)
	writeSizedFile(t, filepath.Join(store, "packs", "gen-old", "index.json"), 2)
	writeBytesFile(t, filepath.Join(store, "packs", "CURRENT"), []byte("gen-current\n"))

	snapshotA := filepath.Join(store, "fs", "snapshots", "managed-a", "native.jsonl")
	if err := os.MkdirAll(filepath.Dir(snapshotA), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(nativeA, snapshotA); err != nil {
		t.Fatalf("hard-link retained snapshot: %v", err)
	}
	snapshotB := writeSizedFile(t, filepath.Join(store, "fs", "snapshots", "managed-b", "native.jsonl"), 20)

	sessionA := filepath.Join(store, "fs", "sessions", "managed-a")
	deltaA := writeSizedFile(t, filepath.Join(sessionA, "delta.jsonl"), 4)
	backingA := writeSizedFile(t, filepath.Join(sessionA, "backing-00000000000000000002.jsonl"), 17)
	writeJSONFile(t, filepath.Join(sessionA, "state.json"), stateFixture(t, "managed-a", manifestA, 100, deltaA, backingA, snapshotA))

	sessionB := filepath.Join(store, "fs", "sessions", "managed-b")
	deltaB := writeSizedFile(t, filepath.Join(sessionB, "delta.jsonl"), 5)
	writeSizedFile(t, filepath.Join(sessionB, "delta-00000000000000000001.jsonl"), 6)
	writeJSONFile(t, filepath.Join(sessionB, "state.json"), stateFixture(t, "managed-b", manifestB, 20, deltaB, "", snapshotB))

	scratch := writeSizedFile(t, filepath.Join(sessionB, ".compact-00000000000000000001.jsonl"), 25)
	stateTemp := writeSizedFile(t, filepath.Join(sessionB, ".state-compact-00000000000000000002.tmp"), 7)
	writeJSONLine(t, filepath.Join(sessionB, "journal.jsonl"), map[string]any{
		"operation_id": "compact-00000000000000000001",
		"phase":        "prepared",
		"temp_path":    stateTemp,
		"native":       map[string]any{"path": scratch},
	})
	writeSizedFile(t, filepath.Join(sessionB, ".backing-orphan.tmp"), 8)

	writeSizedFile(t, filepath.Join(store, "fs", "fallbacks", "managed-a", "fallback-current.jsonl"), 9)
	writeSizedFile(t, filepath.Join(store, "fs", "retired", "managed-a-1", "state.json"), 11)
	writeSizedFile(t, filepath.Join(store, "fs", "retired", "managed-a-1", "retained-native", "native.jsonl"), 12)

	inventory, err := Scan(context.Background(), Options{StoreDir: store})
	if err != nil {
		t.Fatalf("Scan: %v", err)
	}

	if inventory.LogicalSessionBytes != 92 {
		t.Fatalf("logical session bytes = %d, want 92", inventory.LogicalSessionBytes)
	}
	assertUsage(t, "loose objects", inventory.UniqueLooseObjects, 1, 3)
	assertUsage(t, "current packs", inventory.Packs, 2, 6)
	assertUsage(t, "native sources", inventory.NativeSources, 1, 50)
	assertUsage(t, "retained snapshots", inventory.RetainedSnapshots, 2, 33)
	assertUsage(t, "current fallbacks", inventory.CurrentFallbacks, 1, 9)
	assertUsage(t, "active deltas", inventory.ActiveDeltas, 1, 5)
	assertUsage(t, "writable backings", inventory.WritableBackings, 1, 17)
	assertUsage(t, "old generations", inventory.OldGenerations, 4, 17)
	assertUsage(t, "retirement state", inventory.RetirementState, 2, 23)
	assertUsage(t, "journal recovery", inventory.JournalRecovery, 2, 32)
	assertUsage(t, "unowned temporary", inventory.UnownedTemporary, 1, 8)

	if inventory.TotalPhysicalBytes <= 0 {
		t.Fatalf("total physical bytes = %d", inventory.TotalPhysicalBytes)
	}
	if inventory.HardlinkAliases != 0 {
		t.Fatalf("hard-link aliases = %d, want 0", inventory.HardlinkAliases)
	}
}

// Folding and packing create and remove files in the store while it is counted.
func TestScanCountsAStoreThatIsInUse(t *testing.T) {
	store := t.TempDir()
	objects := filepath.Join(store, "objects", "aa")
	writeSizedFile(t, filepath.Join(objects, "aaaaaaaa.zst"), 3)
	// A session on its way to being published has no state yet.
	writeSizedFile(t, filepath.Join(store, "fs", "sessions", ".codexfold-initial-7-session-123", "delta.jsonl"), 0)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			directory := filepath.Join(objects, fmt.Sprint(i))
			_ = os.Mkdir(directory, 0o700)
			_ = os.WriteFile(filepath.Join(directory, "tmp"), nil, 0o600)
			_ = os.RemoveAll(directory)
		}
	}()
	defer func() { close(stop); <-stopped }()
	for range 500 {
		inventory, err := Scan(context.Background(), Options{StoreDir: store})
		if err != nil {
			t.Fatalf("a temporary file that went away stopped the count: %v", err)
		}
		assertUsage(t, "loose objects", inventory.UniqueLooseObjects, 1, 3)
	}
}

func TestScanConcurrentRetirement(t *testing.T) {
	for _, file := range []string{"delta", "backing"} {
		for _, change := range []string{
			"retired", "missing file", "missing directory", "old retirement", "incomplete retirement",
			"same state in another directory", "hardlinked state", "active again", "invalid suffix", "linked file", "linked directory",
		} {
			t.Run(file+"/"+change, func(t *testing.T) {
				store := t.TempDir()
				const id = "file-abc"
				manifest := writeJSONFile(t, filepath.Join(store, "manifests", id+".json"), manifestFixture(id, "", 64))
				active := filepath.Join(store, "fs", "sessions", id)
				delta := writeSizedFile(t, filepath.Join(active, "delta.jsonl"), 13)
				path, backing := delta, ""
				if file == "backing" {
					backing = writeSizedFile(t, filepath.Join(active, "backing-00000000000000000002.jsonl"), 44)
					path = backing
				}
				original := writeSizedFile(t, filepath.Join(t.TempDir(), "original"), 64)
				state := stateFixture(t, id, manifest, 64, delta, backing, original)
				writeJSONFile(t, filepath.Join(active, "state.json"), state)
				options := Options{StoreDir: store}
				s, ok, err := prepareScanner(t.Context(), options)
				if err != nil || !ok {
					t.Fatalf("prepare scanner: %v, %v", ok, err)
				}
				// The service moves the whole directory in one step between
				// reading the state and looking up the size of the active file.
				retired := filepath.Join(store, "fs", "retired", id+"-123")
				if err := os.MkdirAll(filepath.Dir(retired), 0700); err != nil {
					t.Fatal(err)
				}
				switch change {
				case "missing file":
					err = os.Remove(path)
				case "missing directory":
					err = os.Rename(active, filepath.Join(store, "unrelated"))
				default:
					if err := os.Rename(active, retired); err != nil {
						t.Fatal(err)
					}
					switch change {
					case "old retirement":
						state["generation"] = 1
						writeJSONFile(t, filepath.Join(retired, "state.json"), state)
					case "incomplete retirement":
						err = os.Remove(filepath.Join(retired, filepath.Base(path)))
					case "same state in another directory", "hardlinked state":
						other := filepath.Join(store, "unrelated")
						if err := os.Rename(retired, other); err != nil {
							t.Fatal(err)
						}
						writeSizedFile(t, filepath.Join(retired, filepath.Base(path)), 13)
						if change == "hardlinked state" {
							err = os.Link(filepath.Join(other, "state.json"), filepath.Join(retired, "state.json"))
						} else {
							writeJSONFile(t, filepath.Join(retired, "state.json"), state)
						}
					case "active again":
						writeJSONFile(t, filepath.Join(active, "state.json"), state)
					case "invalid suffix":
						err = os.Rename(retired, filepath.Join(store, "fs", "retired", id+"-other"))
					case "linked file", "linked directory":
						link := retired
						if change == "linked file" {
							link = filepath.Join(retired, filepath.Base(path))
						}
						target := filepath.Join(store, "unrelated")
						if err := os.Rename(link, target); err != nil {
							t.Fatal(err)
						}
						if err := os.Symlink(target, link); err != nil {
							t.Skipf("creating a test symlink requires permission: %v", err)
						}
					}
				}
				if err != nil {
					t.Fatal(err)
				}
				// Collection also lists the active directory after taking
				// its snapshot. A move must stop this pass before deletion.
				if change != "missing file" && change != "active again" {
					builder := &gcBuilder{
						ctx: t.Context(), scanner: s,
						candidates: make(map[string]CandidateKind),
						options:    GCOptions{Now: time.Now},
					}
					listErr := builder.discoverCandidates()
					if !errors.Is(listErr, os.ErrNotExist) || errors.Is(listErr, ErrManagedSessionBusy) != (change == "retired") {
						t.Fatalf("collection after %s: %v", change, listErr)
					}
					if len(builder.candidates) != 0 || len(s.managedStates) != 1 {
						t.Fatal("collection used an incomplete session list")
					}
					if err := builder.discoverCandidateKind(CandidateSessionGeneration); !errors.Is(err, os.ErrNotExist) || errors.Is(err, ErrManagedSessionBusy) {
						t.Fatalf("revalidation lost the original error: %v", err)
					}
				}
				err = s.calculateLogicalBytes()
				if change != "retired" {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("missing active data was not reported: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := s.walkStore(); err != nil {
					t.Fatal(err)
				}
				if err := s.addExternalReferences(); err != nil {
					t.Fatal(err)
				}
				fresh, err := Scan(t.Context(), options)
				if err != nil || !reflect.DeepEqual(s.result, fresh) {
					t.Fatalf("inventory after move %+v, fresh %+v, err %v", s.result, fresh, err)
				}
			})
		}
	}
}

func TestScanRejectsAPublishedSessionWithoutState(t *testing.T) {
	store := t.TempDir()
	writeSizedFile(t, filepath.Join(store, "fs", "sessions", "session", "delta.jsonl"), 5)
	if _, err := Scan(context.Background(), Options{StoreDir: store, AllowMetadataIssues: true}); err == nil {
		t.Fatal("a session that lost its state was counted as if nothing had happened")
	}
}

func TestScanDoesNotCountManagedVirtualRouteAsNativeSource(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	virtualRoute := writeSizedFile(t, filepath.Join(root, "mount", "session.jsonl"), 64)
	manifestPath := filepath.Join(store, "manifests", "session.json")
	writeJSONFile(t, manifestPath, manifestFixture("session", virtualRoute, 64))
	sessionRoot := filepath.Join(store, "fs", "sessions", "session")
	delta := writeSizedFile(t, filepath.Join(sessionRoot, "delta.jsonl"), 3)
	writeJSONFile(t, filepath.Join(sessionRoot, "state.json"), stateFixture(t, "session", manifestPath, 64, delta, "", ""))

	inventory, err := Scan(context.Background(), Options{StoreDir: store})
	if err != nil {
		t.Fatal(err)
	}
	if inventory.NativeSources.Files != 0 || inventory.NativeSources.PhysicalBytes != 0 {
		t.Fatalf("managed virtual route was counted as a native source: %#v", inventory.NativeSources)
	}
	if inventory.LogicalSessionBytes != 67 {
		t.Fatalf("logical bytes = %d, want 67", inventory.LogicalSessionBytes)
	}
}

func TestScanRejectsPathsOutsideTheDeclaredStore(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	manifest := filepath.Join(store, "manifests", "session.json")
	native := writeSizedFile(t, filepath.Join(root, "native.jsonl"), 4)
	writeJSONFile(t, manifest, manifestFixture("session", native, 4))
	writeJSONFile(t, filepath.Join(store, "fs", "sessions", "session", "state.json"), stateFixture(t,
		"session",
		manifest,
		4,
		filepath.Join(root, "unsafe-delta.jsonl"),
		"",
		native,
	))

	if _, err := Scan(context.Background(), Options{StoreDir: store}); err == nil {
		t.Fatal("Scan should reject a managed data path outside its session directory")
	}
}

func TestScannerRecognizesCanonicalNestedMount(t *testing.T) {
	store := filepath.Join(t.TempDir(), "store")
	canonical := filepath.Join(filepath.Dir(store), "canonical-store")
	s := &scanner{
		store:          store,
		canonicalStore: canonical,
		nestedMounts: map[string]struct{}{
			filepath.Join(canonical, "nested", "mount"): {},
		},
	}
	if !s.isNestedMount(filepath.Join(store, "nested", "mount")) {
		t.Fatal("canonical nested mount was not recognized")
	}
	if s.isNestedMount(filepath.Join(store, "nested")) || s.isNestedMount(store) {
		t.Fatal("ordinary storage directory was treated as a mount")
	}
}

func assertUsage(t *testing.T, name string, usage FileUsage, files int, apparentBytes int64) {
	t.Helper()
	if usage.Files != files || usage.ApparentBytes != apparentBytes {
		t.Fatalf("%s usage = %#v, want files=%d apparent_bytes=%d", name, usage, files, apparentBytes)
	}
}

func manifestFixture(sessionID string, rolloutPath string, sourceBytes int64) map[string]any {
	return map[string]any{
		"version": 1,
		"kind":    "fold-v1",
		"session": map[string]any{"id": sessionID, "rollout_path": rolloutPath},
		"source":  map[string]any{"bytes": sourceBytes, "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		"parts": []map[string]any{{
			"kind": "residual",
			"object": map[string]any{
				"sha256":    "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				"raw_bytes": sourceBytes,
			},
		}},
	}
}

func stateFixture(t *testing.T, sessionID string, manifestPath string, baseBytes int64, deltaPath string, backingPath string, snapshotPath string) map[string]any {
	t.Helper()
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read manifest fixture: %v", err)
	}
	digest := sha256.Sum256(manifestData)
	return map[string]any{
		"version":         2,
		"session_id":      sessionID,
		"generation":      2,
		"manifest_path":   manifestPath,
		"manifest_sha256": hex.EncodeToString(digest[:]),
		"base_bytes":      baseBytes,
		"base_sha256":     "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"delta_path":      deltaPath,
		"backing_path":    backingPath,
		"native_snapshot": map[string]any{"path": snapshotPath, "bytes": baseBytes, "sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	}
}

func writeJSONFile(t *testing.T, path string, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeJSONLine(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeSizedFile(t *testing.T, path string, size int64) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	buffer := make([]byte, size)
	for i := range buffer {
		buffer[i] = byte('a' + i%26)
	}
	if _, err := file.Write(buffer); err != nil {
		_ = file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeBytesFile(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// atLook does something when the scan asks for the nth time whether to go on,
// which it does before each file.
type atLook struct {
	context.Context
	looks *int
	n     int
	then  func()
}

func (c atLook) Err() error {
	if *c.looks++; *c.looks == c.n {
		c.then()
	}
	return c.Context.Err()
}

// Clearing away a deleted session moves its folder while the store is read.
func TestScanWhileADeletedSessionIsCleared(t *testing.T) {
	for _, moment := range []string{"before its manifest is read", "before its state is read", "before its manifest is checked", "before its file is measured"} {
		for _, change := range []string{"deleted", "deleted, and its manifest stays", "no record", "record of another session", "record of another kind", "its folder is there"} {
			t.Run(moment+"/"+change, func(t *testing.T) {
				store := t.TempDir()
				const id, other = "file-b", "file-c"
				var active string
				var manifest string
				for _, name := range []string{other, id} {
					manifest = writeJSONFile(t, filepath.Join(store, "manifests", name+".json"), manifestFixture(name, "", 64))
					active = filepath.Join(store, "fs", "sessions", name)
					delta := writeSizedFile(t, filepath.Join(active, "delta.jsonl"), 13)
					backing := writeSizedFile(t, filepath.Join(active, "backing-00000000000000000002.jsonl"), 44)
					writeJSONFile(t, filepath.Join(active, "state.json"), stateFixture(t, name, manifest, 64, delta, backing, ""))
				}
				clear := func() {
					record := map[string]any{"kind": "codexfold-managed-session-deletion", "session_id": id, "manifest_path": manifest}
					switch change {
					case "record of another session":
						record["session_id"] = other
					case "record of another kind":
						record["kind"] = "something"
					}
					if change != "no record" {
						writeJSONFile(t, filepath.Join(store, "fs", "deletions", id+".json"), record)
					}
					if change == "its folder is there" {
						for _, name := range []string{"state.json", "backing-00000000000000000002.jsonl"} {
							if err := os.Remove(filepath.Join(active, name)); err != nil {
								t.Fatal(err)
							}
						}
						return
					}
					gone := filepath.Join(store, "fs", "deleted", id, "token")
					if err := os.MkdirAll(gone, 0o700); err != nil {
						t.Fatal(err)
					}
					if err := os.Rename(active, filepath.Join(gone, "session")); err != nil {
						t.Fatal(err)
					}
					if change == "deleted" {
						if err := os.Rename(manifest, filepath.Join(gone, "manifest.json")); err != nil {
							t.Fatal(err)
						}
					}
				}
				options := Options{StoreDir: store}
				s, ok, err := prepareScanner(t.Context(), options)
				if err != nil || !ok {
					t.Fatalf("prepare scanner: %v, %v", ok, err)
				}
				switch moment {
				case "before its manifest is read": // the first time is for the folder
					if change == "deleted, and its manifest stays" || change == "its folder is there" {
						t.Skip("then nothing is missing")
					}
					s.ctx = atLook{t.Context(), new(int), 2, func() {
						clear()
						if change != "deleted" {
							_ = os.Remove(manifest)
						}
					}}
					s.primaryManifests = map[string]manifestRecord{}
					err = s.loadManifests()
				case "before its state is read":
					s.ctx = atLook{t.Context(), new(int), 1, clear}
					s.managedStates, s.backings = map[string]stateRecord{}, map[string]struct{}{}
					err = s.loadStatesAndJournals()
				default:
					clear()
				}
				if err == nil && moment == "before its manifest is checked" {
					err = s.validateManagedReferences()
				}
				if err == nil {
					err = s.calculateLogicalBytes()
				}
				if change != "deleted" && change != "deleted, and its manifest stays" {
					if !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("a missing file was not reported: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(s.walkStore(), s.addExternalReferences()); err != nil {
					t.Fatal(err)
				}
				fresh, err := Scan(t.Context(), options)
				if err != nil || !reflect.DeepEqual(s.result, fresh) {
					t.Fatalf("%+v, fresh %+v, err %v", s.result, fresh, err)
				}
			})
		}
	}
}

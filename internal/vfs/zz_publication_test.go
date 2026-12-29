package vfs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
)

func TestSessionStateIssuesDuringSnapshotPublication(t *testing.T) {
	root := t.TempDir()
	manifest, reader, original := sessionFixture(t, root)
	id := manifest.Session.ID
	snap := filepath.Join(root, "fs", "snapshots", id, "native.jsonl")
	if err := os.MkdirAll(filepath.Dir(snap), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(manifest.Session.RolloutPath, snap); err != nil {
		t.Fatal(err)
	}
	opts := SessionOptions{Root: root, ManifestPath: fold.ManifestPath(root, id), Manifest: manifest, Reader: reader,
		NativeSnapshot: NativeFile{Path: snap, Bytes: manifest.Source.Bytes, SHA256: manifest.Source.SHA256}}
	s, err := OpenSession(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	w, err := s.OpenWriter()
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.MaterializeCurrent(t.Context(), filepath.Join(root, "visible"), false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := InspectSessionState(s.statePath)
	if err != nil {
		t.Fatal(err)
	}
	want := before
	want.Generation++
	want.NativeSnapshot = NativeFile{}
	called := false
	benchAfterCatalog = func(path string, state SessionState) {
		called = true
		if path != s.statePath || state != want {
			t.Fatal("unrelated publication")
		}
		disk, _, err := readSessionState(path)
		if err != nil || disk != before {
			t.Fatalf("primary changed early: %v", err)
		}
		chain, err := loadCatalogStateCheckpoint(filepath.Dir(path), id)
		if err != nil || chain.checkpoint.State != want {
			t.Fatalf("wrong next checkpoint: %v", err)
		}
		proof, err := LoadNativeRetirementProof(filepath.Join(filepath.Dir(path), NativeRetirementFilename))
		if err != nil || proof.Snapshot != before.NativeSnapshot || proof.StateGeneration != before.Generation {
			t.Fatalf("wrong retirement proof: %v", err)
		}
		states, issues, err := DiscoverSessionStatesDetailedReadOnly(root)
		if err != nil || len(states) != 0 || len(issues) != 1 || issues[0].Kind != SessionStateIssueInvalidState ||
			!strings.Contains(issues[0].Err.Error(), "primary session state differs from its published checkpoint") {
			t.Fatalf("during commit: %d %v %v", len(states), issues, err)
		}
		data, err := os.ReadFile(snap)
		if err != nil || !bytes.Equal(data, original) {
			t.Fatalf("unverified original: %v", err)
		}
		t.Logf("catalog published, primary pending: generation %d -> %d, only native snapshot cleared, old original exact, %v", before.Generation, want.Generation, issues[0].Err)
	}
	defer func() { benchAfterCatalog = nil }()
	proof, err := s.RetireNativeSnapshot(before.NativeSnapshot, v)
	benchAfterCatalog = nil
	if err != nil || !called {
		t.Fatalf("publication: %v, observed=%v", err, called)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	actual, err := InspectSessionState(s.statePath)
	if err != nil || actual != want {
		t.Fatalf("inconsistent after publication: %v", err)
	}
	if err := ValidateNativeRetirementProofForState(root, actual, proof); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(snap); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("original not retired: %v", err)
	}
	opts.DeferRecovery = true
	if _, err := OpenSession(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "persisted session state does not match the requested manifest") {
		t.Fatalf("stale request unexpectedly opened: %v", err)
	} else {
		t.Logf("stale snapshot in otherwise identical request: %v", err)
	}
	opts.NativeSnapshot = actual.NativeSnapshot
	reloaded, err := OpenSession(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	h, err := reloaded.OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if !bytes.Equal(readHandle(t, h), original) {
		t.Fatal("reopened bytes incorrect")
	}
	t.Logf("published primary and proof verified, fresh request opens, all %d bytes match", len(original))
}

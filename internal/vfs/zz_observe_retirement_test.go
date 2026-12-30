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

func TestSessionStateIssuesObserverRejectsOtherChanges(t *testing.T) {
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

	prior, err := os.ReadFile(s.statePath)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := s.RetireNativeSnapshot(before.NativeSnapshot, v)
	if err != nil {
		t.Fatal(err)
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
	var checked *checkedPublication
	warning := observeCheckpointDifference(s.statePath, before, prior, actual)
	if !errors.As(warning, &checked) {
		t.Fatal("observer failed to prove a real retirement")
	}
	bad := actual
	bad.Generation++
	if checkPublication(s.statePath, before, bad, prior, "bad") == nil {
		t.Fatal("accepted generation jump")
	}
	bad = actual
	bad.DeltaPath += ".other"
	if checkPublication(s.statePath, before, bad, prior, "bad") == nil {
		t.Fatal("accepted changed delta")
	}
	if checkPublication(s.statePath, before, actual, append(prior, ' '), "bad") == nil {
		t.Fatal("accepted wrong previous bytes")
	}
	forged := before
	forged.NativeSnapshot.SHA256 = strings.Repeat("1", 64)
	if checkPublication(s.statePath, forged, actual, nil, "bad") == nil {
		t.Fatal("accepted unrelated snapshot")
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

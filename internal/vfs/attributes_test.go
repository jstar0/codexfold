package vfs

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestAttributesStayThroughFoldingAndBack(t *testing.T) {
	root := t.TempDir()
	manifest, reader, _ := sessionFixture(t, root)
	when := time.Unix(1_700_000_000, 123_456_700)
	mode := os.FileMode(0o640)
	if runtime.GOOS == "windows" {
		mode = 0o666
	}
	original := filepath.Join(root, "original.jsonl")
	if err := os.WriteFile(original, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(original, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(original, when, when); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(original)
	if err != nil {
		t.Fatal(err)
	}
	want := func(path string, written bool) {
		t.Helper()
		got, err := os.Stat(path)
		if err != nil || got.Mode().Perm() != mode || got.ModTime().Equal(when) == written {
			t.Fatalf("%s: %v %v %v", filepath.Base(path), got.Mode(), got.ModTime(), err)
		}
	}

	session := openFixtureSession(t, root, manifest, reader, nil)
	if err := session.KeepAttributes(info); err != nil {
		t.Fatal(err)
	}
	want(session.MetadataPath(), false)
	unfolded, err := session.MaterializeCurrent(context.Background(), filepath.Join(root, "unfolded.jsonl"), false)
	if err != nil {
		t.Fatal(err)
	}
	want(unfolded.Path, false)

	// Rewriting the middle of a file moves the session to a file of its own.
	writer, err := session.OpenWriter()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.WriteAt(context.Background(), []byte("X"), 0); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if session.State().BackingPath == "" {
		t.Fatal("the session did not move")
	}
	want(session.MetadataPath(), true)
}

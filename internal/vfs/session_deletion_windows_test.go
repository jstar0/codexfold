package vfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func openDeletionStore(t *testing.T) (*sessionDeletionStoreRoot, string) {
	t.Helper()
	root := t.TempDir()
	store, err := openSessionDeletionStoreRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.root.Close() })
	return store, root
}

func TestSessionDeletionRenameNeverReplaces(t *testing.T) {
	store, root := openDeletionStore(t)
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	for path, content := range map[string]string{source: "source", target: "target"} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := sessionDeletionRenameNoReplace(store, source, target); !errors.Is(err, os.ErrExist) {
		t.Fatalf("rename over a file: %v", err)
	}
	for path, content := range map[string]string{source: "source", target: "target"} {
		if got, err := os.ReadFile(path); err != nil || string(got) != content {
			t.Fatalf("%s holds %q (%v)", path, got, err)
		}
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := sessionDeletionRenameNoReplace(store, source, target); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "source" {
		t.Fatalf("moved file holds %q (%v)", got, err)
	}
}

func TestSessionDeletionObjectTellsFilesApart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	identify := func() SessionDeletionPurgeObject {
		t.Helper()
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		object, err := sessionDeletionObjectFromFile(file, nil)
		if err != nil {
			t.Fatal(err)
		}
		return object
	}
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	first := identify()
	write("two")
	if again := identify(); again != first {
		t.Fatalf("writing changed the identity: %+v, then %+v", first, again)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	write("three")
	if replaced := identify(); replaced.Inode == first.Inode && replaced.Generation == first.Generation {
		t.Fatalf("another file has the same identity: %+v", replaced)
	}
}

// A named stream would be lost without anyone being told.
func TestSessionDeletionRefusesNamedStreams(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	capture := func() error {
		file, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		_, err = captureSessionDeletionXattrs(file, nil, path)
		return err
	}
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := capture(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+":Zone.Identifier", []byte("[ZoneTransfer]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := capture(); err == nil || !strings.Contains(err.Error(), "named streams") {
		t.Fatalf("a named stream went unnoticed: %v", err)
	}
}

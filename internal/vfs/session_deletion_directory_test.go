package vfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeletionDirectoryIsCheckedFromTheStoreDown(t *testing.T) {
	path := t.TempDir()
	outside := t.TempDir()
	inner := filepath.Join(path, "fs", "deleted", "session")
	for _, folder := range []string{inner, filepath.Join(outside, "session")} {
		if err := errors.Join(os.MkdirAll(folder, 0o700), os.WriteFile(filepath.Join(folder, "file"), []byte("inside"), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	store, err := openSessionDeletionStoreRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	directory, name, err := store.openParent(filepath.Join(inner, "file"))
	if err != nil {
		t.Fatal(err)
	}
	identity, err := directory.captureStableRegularFile(name)
	if err := errors.Join(err, directory.Close()); err != nil {
		t.Fatal(err)
	}
	if identity.Path != filepath.Join(inner, "file") || identity.Bytes != 6 || identity.SHA256 != digestDeletionBytes([]byte("inside")) {
		t.Fatalf("captured %+v", identity)
	}
	// Nothing stays open that would keep the folder from being moved.
	moved := filepath.Join(path, "fs", "moved")
	if err := os.Rename(filepath.Dir(inner), moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(moved, filepath.Dir(inner)); err != nil {
		t.Fatal(err)
	}

	if _, _, err := store.openParent(filepath.Join(path, "fs", "missing", "file")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing folder: %v", err)
	}
	if _, err := store.openDirectory(filepath.Join(inner, "file")); err == nil {
		t.Fatal("a file was opened as a folder")
	}
	if _, _, err := store.openParent(filepath.Join(outside, "session", "file")); err == nil {
		t.Fatal("a folder outside the store was opened")
	}
	link := filepath.Join(path, "fs", "link")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("links cannot be made here: %v", err)
	}
	for _, folder := range []string{link, filepath.Join(link, "session")} {
		if _, err := store.openDirectory(folder); err == nil {
			t.Fatalf("a folder behind a link was opened: %s", folder)
		}
	}
}

func TestDeletionNoteIsReadAsAWhole(t *testing.T) {
	path := t.TempDir()
	store, err := openSessionDeletionStoreRoot(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	directory, err := store.openDirectory(path)
	if err != nil {
		t.Fatal(err)
	}
	defer directory.Close()
	if err := os.WriteFile(filepath.Join(path, "note.json"), []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := directory.readRegularFileOnce("note.json", 7); err != nil || string(data) != "content" {
		t.Fatalf("read %q, %v", data, err)
	}
	if _, err := directory.readRegularFileOnce("note.json", 6); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("a note over the limit: %v", err)
	}
	if _, err := directory.readRegularFileOnce("missing.json", 7); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a missing note: %v", err)
	}
	if err := os.Mkdir(filepath.Join(path, "folder.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := directory.readRegularFileOnce("folder.json", 7); err == nil {
		t.Fatal("a folder was read as a note")
	}
}

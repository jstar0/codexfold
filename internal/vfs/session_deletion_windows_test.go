package vfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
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

// The same goes for an extended attribute, on a file and on a folder.
func TestSessionDeletionRefusesExtendedAttributes(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "file")
	if err := os.WriteFile(path, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, root} {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(name, windows.FILE_GENERIC_READ|windows.FILE_WRITE_EA, windows.FILE_SHARE_READ, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
		if err != nil {
			t.Fatal(err)
		}
		file := os.NewFile(uintptr(handle), path)
		defer file.Close()
		if _, err := captureSessionDeletionXattrs(file, nil, path); err != nil {
			t.Fatal(err)
		}
		// FILE_FULL_EA_INFORMATION: no next entry, no flags, the lengths of the
		// name and the value, the name with its end, the value.
		attribute := append([]byte{0, 0, 0, 0, 0, 4, 5, 0}, "NOTE\x00value"...)
		var status windows.IO_STATUS_BLOCK
		if result, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtSetEaFile").Call(uintptr(handle),
			uintptr(unsafe.Pointer(&status)), uintptr(unsafe.Pointer(&attribute[0])), uintptr(len(attribute))); result != 0 {
			t.Fatal(windows.NTStatus(result))
		}
		if _, err := captureSessionDeletionXattrs(file, nil, path); err == nil || !strings.Contains(err.Error(), "extended attributes") {
			t.Fatalf("an extended attribute went unnoticed: %v", err)
		}
	}
}

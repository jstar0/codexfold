package mountid

import (
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

func TestOpenFilesAreSeenByOthersUntilTheyAreClosed(t *testing.T) {
	mount := filepath.Join(t.TempDir(), "mount")
	if _, err := ReadOpenFiles(mount); err == nil {
		t.Fatal("there is no service, and its open files are known")
	}
	files, err := ShareOpenFiles(mount)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(want ...uint32) {
		t.Helper()
		if got, err := ReadOpenFiles(mount); err != nil || !slices.Equal(got, want) {
			t.Fatalf("got %v, %v, want %v", got, err, want)
		}
	}
	expect()
	first, second := files.Opened(7), files.Opened(9)
	expect(7, 9)
	first()
	expect(9)
	third := files.Opened(9)
	expect(9, 9)
	second()
	third()
	expect()

	// More than there is room for, all at once.
	var all sync.WaitGroup
	for range 4 * len(openPrograms{}) {
		all.Go(func() {
			closed := files.Opened(5)
			closed()
		})
	}
	all.Wait()
	expect()
	for range 2 * len(openPrograms{}) {
		files.Opened(5)
	}
	if got, err := ReadOpenFiles(mount); err != nil || len(got) != len(openPrograms{}) {
		t.Fatalf("%d, %v", len(got), err)
	}
	// The next service begins with an empty list.
	if _, err := ShareOpenFiles(mount); err != nil {
		t.Fatal(err)
	}
	expect()
}

func TestListensSaysWhetherThereIsAService(t *testing.T) {
	mount := filepath.Join(t.TempDir(), "mount")
	expect := func(want bool) {
		t.Helper()
		if got, err := Listens(mount); err != nil || got != want {
			t.Fatalf("got %t, %v, want %t", got, err, want)
		}
	}
	expect(false)
	end, err := Serve(Own{MountPoint: mount, Identity: func() ([]byte, error) { select {} }})
	if err != nil {
		t.Fatal(err)
	}
	expect(true)
	end()
	expect(false)
}

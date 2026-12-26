package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A program can write to a file, leave its size as it is and put the old
// modification time back. Lstat has to show that all the same.
func TestLstatShowsAWriteThatHidesItself(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session")
	if err := os.WriteFile(path, []byte("before"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Lstat(path)
	if err != nil || !FileMetadataUnchanged(before, again) {
		t.Fatalf("a file that nobody touched seems changed: %v", err)
	}
	time.Sleep(20 * time.Millisecond) // the clock of the file times is coarse

	// The writer keeps the file open, as Codex does.
	writer, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.WriteAt([]byte("AFTER!"), 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	after, err := Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the write is not hidden: %v %v", after.Size(), after.ModTime())
	}
	if FileMetadataUnchanged(before, after) {
		t.Fatal("the write was not noticed")
	}
}

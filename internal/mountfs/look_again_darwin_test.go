package mountfs

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLookAgainLeavesOrdinaryFoldersAlone(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Making something here changes this time, even if it is removed again.
	before := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(root, before, before); err != nil {
		t.Fatal(err)
	}
	if LookAgain([]string{file, filepath.Join(root, "missing")}) == nil {
		t.Fatal("an ordinary folder was taken for the mount")
	}
	if info, err := os.Stat(root); err != nil || !info.ModTime().Equal(before) {
		t.Fatalf("something was made in the folder: %v", err)
	}
	if err := LookAgain([]string{filepath.Join(root, "missing", "below")}); err != nil {
		t.Fatalf("a folder that is gone needs no second look: %v", err)
	}
}

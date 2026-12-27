package mountfs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookAgainMakesAndChangesNothing(t *testing.T) {
	root := t.TempDir()
	file, folder, missing := filepath.Join(root, "file"), filepath.Join(root, "folder"), filepath.Join(root, "missing")
	if err := os.WriteFile(file, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := LookAgain([]string{file, folder, missing, filepath.Join(missing, "below")}); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 2 {
		t.Fatalf("the folder holds %v: %v", entries, err)
	}
	if content, err := os.ReadFile(file); err != nil || string(content) != "content" {
		t.Fatalf("the file holds %q: %v", content, err)
	}
}

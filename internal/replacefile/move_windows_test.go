package replacefile

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMoveWaitsForAnOpenFileInTheFolder(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "source"), filepath.Join(root, "target")
	if err := os.Mkdir(source, 0o700); err != nil {
		t.Fatal(err)
	}
	file, err := os.Create(filepath.Join(source, "file"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(200*time.Millisecond, func() { _ = file.Close() })
	if err := Move(source, target); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "file")); err != nil {
		t.Fatal(err)
	}
}

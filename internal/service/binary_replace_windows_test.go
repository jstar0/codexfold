package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Something always reads a program for a moment: a virus scanner, or CodexFold
// when it computes the program's hash.
func TestReplaceServiceBinaryWaitsForAReader(t *testing.T) {
	root := t.TempDir()
	source, target := filepath.Join(root, "new.exe"), filepath.Join(root, "codexfold.exe")
	for path, content := range map[string]string{source: "new", target: "old"} {
		if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	reader, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { _ = reader.Close() })
	if err := replaceServiceBinary(source, target); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); err != nil || string(got) != "new" {
		t.Fatalf("program = %q err=%v", got, err)
	}
	if left, err := replacedBinaries(target); err != nil || len(left) != 0 {
		t.Fatalf("left behind: %v err=%v", left, err)
	}
}

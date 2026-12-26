package junction

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSetLeadsToTheTargetAndGetReadsItBack(t *testing.T) {
	root := t.TempDir()
	target, link := filepath.Join(root, "目标 folder"), filepath.Join(root, "link")
	for _, directory := range []string{target, link} {
		if err := os.Mkdir(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(target, "file"), []byte("bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Set(link, `\??\`+target, "label"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(link, "file")); err != nil || string(data) != "bytes" {
		t.Fatalf("read through the junction = %q, %v", data, err)
	}
	if got, label, err := Get(link); err != nil || got != `\??\`+target || label != "label" {
		t.Fatalf("Get = %q, %q, %v", got, label, err)
	}
	if _, _, err := Get(target); err == nil {
		t.Fatal("an ordinary folder passed for a junction")
	}
	// Removing the link leaves the folder it led to alone.
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "file")); err != nil {
		t.Fatal(err)
	}
}

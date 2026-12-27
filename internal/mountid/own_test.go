package mountid

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestOwnMountIsNeverReadThroughTheSystem(t *testing.T) {
	root := t.TempDir()
	mount, other := filepath.Join(root, "mount"), filepath.Join(root, "other")
	for _, directory := range []string{filepath.Join(mount, "sessions"), other} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, directory := range []string{mount, other} {
		if err := os.WriteFile(filepath.Join(directory, Path), []byte("from the system"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var asked []string
	end, err := Serve(Own{
		MountPoint: mount,
		Identity:   func() ([]byte, error) { return []byte("direct"), nil },
		Lstat: func(relative string) (fs.FileInfo, error) {
			asked = append(asked, filepath.ToSlash(relative))
			return nil, fs.ErrNotExist
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	read := func(path, want string) {
		t.Helper()
		if got, err := Read(path); err != nil || string(got) != want {
			t.Fatalf("Read(%s) = %q, %v", path, got, err)
		}
	}
	read(mount, "direct")
	read(other, "from the system")
	_, _ = Lookup(mount)("")
	_, _ = Lookup(filepath.Join(mount, "sessions"))(filepath.Join("2026", "a.jsonl"))
	if len(asked) != 2 || asked[0] != "" || asked[1] != "sessions/2026/a.jsonl" {
		t.Fatalf("asked = %q", asked)
	}
	if info, err := Lookup(other)(Path); err != nil || !info.Mode().IsRegular() || len(asked) != 2 {
		t.Fatalf("another folder: %v, asked %q", err, asked)
	}
	end()
	read(mount, "from the system")
}

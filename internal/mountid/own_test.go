package mountid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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

func TestFilesBehindALinkIntoTheOwnMount(t *testing.T) {
	root := t.TempDir()
	mount, home := filepath.Join(root, "mount"), filepath.Join(root, "home")
	outside := filepath.Join(home, "2026", "b.jsonl")
	if err := errors.Join(os.MkdirAll(filepath.Dir(outside), 0o700), os.WriteFile(outside, nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	// What it leads to does not exist, so the system cannot answer.
	if err := os.Symlink(filepath.Join(mount, "sessions"), filepath.Join(home, "sessions")); err != nil {
		t.Skip(err)
	}
	info, err := os.Lstat(outside)
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	end, err := Serve(Own{MountPoint: mount, Lstat: func(relative string) (fs.FileInfo, error) {
		asked = append(asked, filepath.ToSlash(relative))
		return info, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	files := Files()
	for _, path := range []string{
		filepath.Join(home, "sessions", "2026", "12", "a.jsonl"), outside,
		filepath.Join(home, "sessions", "2026", "12", "b.jsonl"), filepath.Join(mount, "archived_sessions", "c.jsonl"),
	} {
		if _, err := files(path); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"sessions/2026/12/a.jsonl", "sessions/2026/12/b.jsonl", "archived_sessions/c.jsonl"}; !slices.Equal(asked, want) {
		t.Fatalf("asked = %q", asked)
	}
}

func TestResolveStopsAtTheOwnMount(t *testing.T) {
	// The folder for temporary files can be behind a link itself.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, home, outside := filepath.Join(root, "real"), filepath.Join(root, "home"), filepath.Join(root, "outside")
	if err := errors.Join(os.MkdirAll(real, 0o700), os.MkdirAll(outside, 0o700)); err != nil {
		t.Fatal(err)
	}
	// Nothing is at the mount, so the system cannot answer.
	mount := filepath.Join(home, "mount")
	for link, target := range map[string]string{
		home: real, filepath.Join(real, "sessions"): filepath.Join(mount, "sessions"), filepath.Join(real, "other"): outside,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err)
		}
	}
	end, err := Serve(Own{MountPoint: mount})
	if err != nil {
		t.Fatal(err)
	}
	defer end()
	for path, want := range map[string]string{
		filepath.Join(home, "sessions", "2026", "a.jsonl"): filepath.Join(real, "mount", "sessions", "2026", "a.jsonl"),
		filepath.Join(mount, "sessions", "a.jsonl"):        filepath.Join(real, "mount", "sessions", "a.jsonl"),
		mount:                        filepath.Join(real, "mount"),
		filepath.Join(home, "other"): outside,
	} {
		if got, err := Resolve(path); err != nil || got != want {
			t.Errorf("Resolve(%s) = %q, %v, want %q", path, got, err, want)
		}
	}
	if _, err := Resolve(filepath.Join(home, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing file: %v", err)
	}
}

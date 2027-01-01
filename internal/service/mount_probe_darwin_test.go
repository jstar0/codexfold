//go:build darwin

package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidDarwinMountProviderAcceptsNativeFSKitAndFallbackOnly(t *testing.T) {
	tests := []struct {
		filesystem  string
		mountedFrom string
		want        bool
	}{
		{filesystem: "codexfold", mountedFrom: "file:///private/tmp/resource.bin", want: true},
		{filesystem: "CODEXFOLD", mountedFrom: "FILE:///private/tmp/resource.bin", want: true},
		{filesystem: "nfs", mountedFrom: "fuse-t:/private/tmp/resource", want: true},
		{filesystem: "nfs", mountedFrom: "server:/export", want: false},
		{filesystem: "apfs", mountedFrom: "/dev/disk1s1", want: false},
	}
	for _, test := range tests {
		if got := validDarwinMountProvider(test.filesystem, test.mountedFrom); got != test.want {
			t.Errorf("provider filesystem=%q mountedFrom=%q = %t, want %t", test.filesystem, test.mountedFrom, got, test.want)
		}
	}
}

func TestMountedAtFindsMountRootsOnly(t *testing.T) {
	folder := t.TempDir()
	link := filepath.Join(folder, "link")
	if err := os.Symlink("/", link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/dev", link} {
		if mount, err := mountedAt(path); err != nil || mount.Mntonname[0] != '/' {
			t.Errorf("%s: %v", path, err)
		}
	}
	if _, err := mountedAt(folder); err == nil {
		t.Error("an ordinary folder was taken for a mount root")
	}
	if _, err := mountedAt(filepath.Join(folder, "missing")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing path: %v", err)
	}
}

func TestMountPresentFindsMountRoots(t *testing.T) {
	if present, err := MountPresent("/dev"); err != nil || !present {
		t.Fatalf("/dev: %t, %v", present, err)
	}
}

func TestMountPresentRejectsOrdinaryDirectory(t *testing.T) {
	path := t.TempDir()
	present, err := MountPresent(path)
	if err != nil {
		t.Fatal(err)
	}
	if present {
		t.Fatalf("ordinary directory %s reported as a mount root", path)
	}
	missing := path + ".missing"
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("test path unexpectedly exists: %v", err)
	}
	present, err = MountPresent(missing)
	if err != nil || present {
		t.Fatalf("missing path mount presence = %t, %v", present, err)
	}
}

// Nothing can end a call that waits for an extension that hangs.
func TestACallThatNeverReturnsIsLeftBehind(t *testing.T) {
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	if _, err := WithinTime(20*time.Millisecond, func() (int, error) { <-never; return 1, nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if value, err := WithinTime(time.Minute, func() (int, error) { return 1, os.ErrNotExist }); value != 1 || !errors.Is(err, os.ErrNotExist) {
		t.Fatal(value, err)
	}
}

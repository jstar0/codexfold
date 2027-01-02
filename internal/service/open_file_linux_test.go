package service

import (
	"os"
	"path/filepath"
	"testing"
)

// Processes as /proc shows them. What a real mount shows is tested by
// scripts/test-linux-repair.py.
func TestOpenFileInMountReadsWhatTheKernelSays(t *testing.T) {
	const (
		disk  = "29 1 8:1 / / rw - ext4 /dev/sda1 rw\n"
		ours  = disk + "97 29 0:57 / /home/a\\040b/fold-fs rw - fuse.codexfold codexfold rw\n"
		inBox = disk + "310 29 0:57 / /run/host/fold-fs rw - fuse.codexfold codexfold rw\n"
	)
	for name, test := range map[string]struct {
		mounts, fdinfo, maps string
		want                 string
	}{
		"nothing open":            {mounts: ours, fdinfo: "pos:\t0\nflags:\t02\nmnt_id:\t29\n", maps: "7f00-7f01 r-xp 00000000 08:01 42 /usr/bin/x\n"},
		"open":                    {mounts: ours, fdinfo: "pos:\t0\nflags:\t02\nmnt_id:\t97\nino:\t5\n", want: "editor (process 42)"},
		"open in a container":     {mounts: inBox, fdinfo: "mnt_id:\t310\n", want: "editor (process 42)"},
		"mapped and closed":       {mounts: ours, maps: "7f00-7f01 rw-s 00000000 00:39 5 /home/a b/fold-fs/c d\n", want: "editor (process 42)"},
		"does not have the mount": {mounts: disk, fdinfo: "mnt_id:\t97\n"},
		"of somebody else":        {},
	} {
		t.Run(name, func(t *testing.T) {
			proc := t.TempDir()
			for file, content := range map[string]string{
				"self/mountinfo": ours, "42/comm": "editor\n",
				"42/mountinfo": test.mounts, "42/fdinfo/3": test.fdinfo, "42/maps": test.maps,
			} {
				path := filepath.Join(proc, file)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if content == "" {
					continue
				}
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := openFileInMount(proc, "/home/a b/fold-fs"); err != nil || got != test.want {
				t.Errorf("got %q, %v, want %q", got, err, test.want)
			}
		})
	}
	if _, err := openFileInMount("/proc", filepath.Join(t.TempDir(), "no mount")); err == nil {
		t.Error("a folder that is no mount was accepted")
	}
}

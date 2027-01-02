package mountfs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// After a mount is gone, nobody closes what programs had open in it.
func TestReleaseAllClosesWhatIsOpen(t *testing.T) {
	native := t.TempDir()
	if err := os.Mkdir(filepath.Join(native, "sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(native)
	var open []uint64
	for _, name := range []string{"/sessions/a", "/sessions/b"} {
		handle, errno := filesystem.Open(name, os.O_RDWR|os.O_CREATE)
		if errno != 0 {
			t.Fatal(errno)
		}
		if _, errno := filesystem.Write(handle, []byte("content"), 0); errno != 0 {
			t.Fatal(errno)
		}
		open = append(open, handle)
	}
	if err := filesystem.ReleaseAll(); err != nil {
		t.Fatal(err)
	}
	for _, handle := range open {
		if errno := filesystem.Release(handle); errno != syscall.EBADF {
			t.Errorf("handle %d is still there: %v", handle, errno)
		}
	}
	if data, err := os.ReadFile(filepath.Join(native, "sessions", "a")); string(data) != "content" {
		t.Errorf("the file has %q, %v", data, err)
	}
	if err := filesystem.ReleaseAll(); err != nil {
		t.Error(err)
	}
}

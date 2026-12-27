package mountfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/jstar0/codexfold/internal/junction"
	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/windows"
)

// recoverStaleMount removes a mount point whose filesystem is gone. WinFsp
// takes its mount point away when its process ends, but not when the machine
// loses power: then a folder stays behind that leads to a device which no
// longer exists, and nothing could ever be mounted there again.
func recoverStaleMount(mountPoint string) error {
	if _, err := os.Readlink(mountPoint); err != nil {
		// Missing, or an ordinary folder.
		return nil
	}
	target, label, err := junction.Get(mountPoint)
	if err != nil {
		return err
	}
	named := label == mountLabel && strings.HasPrefix(strings.ToLower(target), `\??\volume{`)
	if !named && !isDeviceVolume(target) {
		return errors.New("mount point is a link or belongs to another filesystem")
	}
	if _, err := os.ReadFile(filepath.Join(mountPoint, mountid.Path)); err == nil {
		return errors.New("a healthy CodexFold mount is already active")
	}
	// Windows has two answers for a link to a device that is gone, by whether
	// the link ends in a backslash.
	if _, err := os.Stat(mountPoint); !errors.Is(err, os.ErrNotExist) && !errors.Is(err, windows.ERROR_CANT_RESOLVE_FILENAME) {
		return errors.New("mount point is not proven stale: its filesystem still exists")
	}
	// This removes the link, never what a link leads to.
	return os.Remove(mountPoint)
}

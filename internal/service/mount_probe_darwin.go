//go:build darwin

package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/unix"
)

func defaultMountProbe(path string) error {
	stat, err := mountedAt(path)
	if err != nil {
		return err
	}
	if !validDarwinMountProvider(unix.ByteSliceToString(stat.Fstypename[:]), unix.ByteSliceToString(stat.Mntfromname[:])) {
		return errors.New("mount root is not backed by CodexFold native FSKit or the supported FUSE-T fallback")
	}
	value, err := mountid.Read(path)
	if err != nil {
		return fmt.Errorf("read CodexFold mount identity: %w", err)
	}
	if len(value) == 0 || len(value) > 256 {
		return errors.New("CodexFold mount identity size is invalid")
	}
	if err := mountid.Validate(value); err != nil {
		return err
	}
	return nil
}

// mountedAt finds the mount whose root is path. It asks the system, not the
// mount: the service checks its own mount too, see mountid.Own.
func mountedAt(path string) (unix.Statfs_t, error) {
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return unix.Statfs_t{}, err
	}
	mounts := make([]unix.Statfs_t, count+16)
	if count, err = unix.Getfsstat(mounts, unix.MNT_NOWAIT); err != nil {
		return unix.Statfs_t{}, err
	}
	path = filepath.Clean(path)
	root := filepath.Join(canonicalMountPath(filepath.Dir(path)), filepath.Base(path))
	for _, mount := range mounts[:count] {
		if unix.ByteSliceToString(mount.Mntonname[:]) == root {
			return mount, nil
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return unix.Statfs_t{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return unix.Statfs_t{}, err
		}
		return mountedAt(target)
	}
	return unix.Statfs_t{}, errors.New("path is not a mount root")
}

// MountPresent reports whether path is currently the root of any mounted
// filesystem. It deliberately does not require a healthy CodexFold identity:
// update code must not treat a damaged but still-mounted filesystem as absent.
func MountPresent(path string) (bool, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		if errors.Is(err, unix.ENOENT) {
			return false, nil
		}
		return false, err
	}
	return canonicalMountPath(unix.ByteSliceToString(stat.Mntonname[:])) == canonicalMountPath(path), nil
}

func validDarwinMountProvider(filesystem string, mountedFrom string) bool {
	filesystem = strings.ToLower(strings.TrimSpace(filesystem))
	mountedFrom = strings.ToLower(strings.TrimSpace(mountedFrom))
	return filesystem == "codexfold" || filesystem == "nfs" && strings.HasPrefix(mountedFrom, "fuse-t:")
}

func canonicalMountPath(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return filepath.Clean(resolved)
	}
	return filepath.Clean(path)
}

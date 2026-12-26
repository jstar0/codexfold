package mountid

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Own is the mount this process serves itself.
//
// A process on Windows that reads through its own mount cannot end while such a
// read waits for an answer: the thread waits for the mount, and the mount lasts
// until the thread is gone. Everything that lists the volumes of the computer
// then hangs too. Read and Lookup therefore ask the filesystem directly. Only
// the Windows mount calls Serve; elsewhere they are ordinary file operations.
type Own struct {
	MountPoint string
	// Identity returns what a read of Path in the mount returns.
	Identity func() ([]byte, error)
	// Lstat describes a path below the mount point. "" is the mount point.
	Lstat func(relative string) (fs.FileInfo, error)
}

var own atomic.Pointer[Own]

// Serve makes mount the one this process serves, and answers other processes
// that ask for it, until the returned function runs.
func Serve(mount Own) (end func(), err error) {
	mount.MountPoint = filepath.Clean(mount.MountPoint)
	stop, err := listen(mount)
	if err != nil {
		return nil, err
	}
	own.Store(&mount)
	return func() {
		own.CompareAndSwap(&mount, nil)
		stop()
	}, nil
}

// Read returns the identity of the mount at mountPoint.
func Read(mountPoint string) ([]byte, error) {
	if mount := own.Load(); mount != nil {
		if relative, inside := mount.relative(mountPoint); inside && relative == "" {
			return mount.Identity()
		}
	}
	return os.ReadFile(filepath.Join(mountPoint, Path))
}

// Lookup returns what describes the paths below directory. directory may be in
// the mount or a link that leads into it.
func Lookup(directory string) func(relative string) (fs.FileInfo, error) {
	if mount := own.Load(); mount != nil {
		base, inside := mount.relative(directory)
		if !inside {
			if target, err := os.Readlink(directory); err == nil {
				base, inside = mount.relative(target)
			}
		}
		if inside {
			return func(relative string) (fs.FileInfo, error) {
				return mount.Lstat(filepath.Join(base, relative))
			}
		}
	}
	return func(relative string) (fs.FileInfo, error) {
		if relative == "" {
			return os.Stat(directory)
		}
		return os.Lstat(filepath.Join(directory, relative))
	}
}

func (o *Own) relative(path string) (string, bool) {
	path = filepath.Clean(path)
	if strings.EqualFold(path, o.MountPoint) {
		return "", true
	}
	prefix := o.MountPoint + string(filepath.Separator)
	if len(path) <= len(prefix) || !strings.EqualFold(path[:len(prefix)], prefix) {
		return "", false
	}
	return path[len(prefix):], true
}

package mountid

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
)

// Own is the mount this process serves itself.
//
// A process that is killed while it reads through its own mount cannot end: the
// thread waits for the mount to answer, and the mount lasts until the thread is
// gone. Everybody who uses the mount then hangs too, and no new service starts.
// Read, Lookup, Files and Resolve therefore ask the filesystem directly. The FUSE-T mount
// of macOS does not call Serve; there they are ordinary file operations.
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

// Files returns what describes files by their whole path, as os.Lstat does.
// Folders above a file may be links that lead into the mount. It remembers where
// folders lead, so use it for one pass over many files.
func Files() func(path string) (fs.FileInfo, error) {
	mount := own.Load()
	if mount == nil {
		return os.Lstat
	}
	type place struct {
		relative string
		inside   bool
	}
	places := make(map[string]place)
	var find func(directory string) place
	find = func(directory string) place {
		if known, ok := places[directory]; ok {
			return known
		}
		var found place
		if found.relative, found.inside = mount.relative(directory); !found.inside {
			if parent := filepath.Dir(directory); parent != directory {
				if above := find(parent); above.inside {
					found = place{filepath.Join(above.relative, filepath.Base(directory)), true}
				} else if target, err := os.Readlink(directory); err == nil {
					found.relative, found.inside = mount.relative(target)
				}
			}
		}
		places[directory] = found
		return found
	}
	return func(path string) (fs.FileInfo, error) {
		if folder := find(filepath.Dir(path)); folder.inside {
			return mount.Lstat(filepath.Join(folder.relative, filepath.Base(path)))
		}
		return os.Lstat(path)
	}
}

// Resolve follows the links in path, as filepath.EvalSymlinks does. It takes a
// path in the mount as it is: a mount of CodexFold holds no links.
func Resolve(path string) (string, error) {
	mount := own.Load()
	if mount == nil {
		return filepath.EvalSymlinks(path)
	}
	var find func(path string) (relative string, inside bool)
	find = func(path string) (string, bool) {
		if relative, inside := mount.relative(path); inside {
			return relative, true
		}
		if parent := filepath.Dir(path); parent != path {
			if above, inside := find(parent); inside {
				return filepath.Join(above, filepath.Base(path)), true
			}
		}
		target, err := os.Readlink(path)
		if err != nil {
			return "", false
		}
		return mount.relative(target)
	}
	relative, inside := find(filepath.Clean(path))
	if !inside {
		return filepath.EvalSymlinks(path)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(mount.MountPoint))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(mount.MountPoint), relative), nil
}

func (o *Own) relative(path string) (string, bool) {
	path = filepath.Clean(path)
	if samePath(path, o.MountPoint) {
		return "", true
	}
	prefix := o.MountPoint + string(filepath.Separator)
	if len(path) <= len(prefix) || !samePath(path[:len(prefix)], prefix) {
		return "", false
	}
	return path[len(prefix):], true
}

func samePath(a, b string) bool {
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

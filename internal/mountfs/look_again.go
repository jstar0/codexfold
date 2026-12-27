package mountfs

import (
	"errors"
	"io/fs"
	"os"
)

// SetNameRefresher installs what makes the kernel look again at files that
// appeared or changed behind the mount. It gets their routes.
//
// It asks through the mount, so it has to do that in another process. A service
// that is killed with a file open in its own mount cannot end before the mount
// answers, and the mount may be waiting for the service to end.
func (f *Filesystem) SetNameRefresher(refresh func(routes []string) error) {
	f.mu.Lock()
	f.refreshNames = refresh
	f.mu.Unlock()
}

// LookAgain makes the kernel ask about files that it may remember as missing.
// It forgets that when somebody wants to make something there. A mount of
// CodexFold refuses links, so asking for one never makes anything.
func LookAgain(paths []string) error {
	var failed error
	for _, path := range paths {
		if os.Symlink("codexfold", path) == nil {
			// Not a mount of CodexFold.
			failed = errors.Join(failed, os.Remove(path))
			continue
		}
		info, err := os.Lstat(path)
		if err == nil && info.Mode().IsRegular() {
			var file *os.File
			if file, err = os.Open(path); err == nil {
				err = file.Close()
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

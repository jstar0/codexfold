package mountfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/unix"
)

// LookAgain makes the kernel ask about files that it may remember as missing.
// It forgets that when somebody wants to make something there. A mount of
// CodexFold refuses links, so asking for one never makes anything.
//
// The service may have ended by now, and the path of its mount may lead to an
// ordinary folder. So each folder is opened first and must be in a mount.
func LookAgain(paths []string) error {
	var failed error
	for _, path := range paths {
		if err := lookAgain(path); !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
	}
	return failed
}

func lookAgain(path string) error {
	folder, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer folder.Close()
	if err := requireMounted(folder); err != nil {
		return err
	}
	name := filepath.Base(path)
	if folder.Symlink("codexfold", name) == nil {
		return fmt.Errorf("the mount made a link: %s", path)
	}
	info, err := folder.Lstat(name)
	if err != nil || !info.Mode().IsRegular() {
		return err
	}
	file, err := folder.Open(name)
	if err != nil {
		return err
	}
	return file.Close()
}

func requireMounted(folder *os.Root) error {
	opened, err := folder.Open(".")
	if err != nil {
		return err
	}
	defer opened.Close()
	var stat unix.Statfs_t
	for {
		if err = unix.Fstatfs(int(opened.Fd()), &stat); err != unix.EINTR {
			break
		}
	}
	if filesystem := unix.ByteSliceToString(stat.Fstypename[:]); err == nil && filesystem != "codexfold" &&
		!mountid.IsSpare(filesystem, unix.ByteSliceToString(stat.Mntfromname[:])) {
		err = errors.New("not in a mount of CodexFold")
	}
	if err != nil {
		return fmt.Errorf("%s: %w", folder.Name(), err)
	}
	return nil
}

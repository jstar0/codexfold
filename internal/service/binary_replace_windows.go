package service

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/replacefile"
	"golang.org/x/sys/windows"
)

// companionPrograms are installed next to the service program and have to be of
// the same version.
var companionPrograms = []string{windowsSupervisorName}

// replaceStoppedBinary puts source in place of target in one step. The Task
// Scheduler starts target, so there must be no moment without it: nothing else
// could put it back. A program that has just ended may still be in use shortly.
func replaceStoppedBinary(source string, target string) error {
	return replacefile.Move(source, target)
}

// replaceServiceBinary puts source in place of target. Windows does not replace
// a program that runs, but lets it be renamed, so a running one is moved aside.
// The supervisor or the next replacement deletes it once it no longer runs.
func replaceServiceBinary(source string, target string) error {
	old, err := replacedBinaries(target)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		for _, path := range old {
			_ = os.Remove(path)
		}
	}
	err = os.Rename(source, target)
	if err == nil || !errors.Is(err, fs.ErrPermission) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return err
	}
	aside := fmt.Sprintf("%s%020d", replacedPrefix(target), time.Now().UnixNano())
	// Running programs can be renamed, but not while something reads them.
	if err := replacefile.Move(target, aside); err != nil {
		return err
	}
	if err := replacefile.Move(source, target); err != nil {
		return errors.Join(err, replacefile.Move(aside, target))
	}
	_ = os.Remove(aside)
	return nil
}

// recoverReplacedBinary finishes a replacement that was cut off after the old
// program had been moved aside, by putting it back. When the new program is in
// place, the old ones that no longer run are deleted.
func recoverReplacedBinary(target string) error {
	// Listed first, so that one moved aside after target was seen stays.
	old, err := replacedBinaries(target)
	if err != nil || len(old) == 0 {
		return err
	}
	if _, err := os.Lstat(target); err == nil {
		for _, path := range old {
			_ = os.Remove(path)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return replacefile.Move(old[len(old)-1], target)
}

func replacedPrefix(target string) string {
	return filepath.Join(filepath.Dir(target), "."+filepath.Base(target)+".replaced-")
}

// replacedBinaries lists what was moved aside, the latest last.
func replacedBinaries(target string) ([]string, error) {
	prefix := replacedPrefix(target)
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), filepath.Base(prefix)) {
			paths = append(paths, filepath.Join(filepath.Dir(target), entry.Name()))
		}
	}
	slices.Sort(paths)
	return paths, nil
}

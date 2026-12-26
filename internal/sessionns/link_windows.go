package sessionns

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jstar0/codexfold/internal/junction"
)

// The namespace links are junctions on Windows. Symbolic links need
// administrator rights or developer mode; junctions need neither and lead to
// any folder on this computer.

func isNamespaceLink(info os.FileInfo) bool {
	return info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

func createNamespaceLink(target, link string) error {
	target = filepath.Clean(target)
	if !filepath.IsAbs(target) || len(filepath.VolumeName(target)) != 2 {
		return errors.New("a junction needs an absolute target on a local drive")
	}
	// Mkdir fails when the name is taken, so nothing is ever replaced.
	if err := os.Mkdir(link, 0o700); err != nil {
		return err
	}
	if err := junction.Set(link, `\??\`+target, target); err != nil {
		return errors.Join(err, os.Remove(link))
	}
	return nil
}

package sessionns

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jstar0/codexfold/internal/junction"
	"github.com/jstar0/codexfold/internal/replacefile"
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
	// A junction is a folder first and a link afterwards. Between the two it
	// would look like a session folder without files, so it is made under
	// another name and gets its own in one step.
	if err := removeUnfinishedLink(link); err != nil {
		return err
	}
	unfinished := unfinishedLink(link)
	if err := os.Mkdir(unfinished, 0o700); err != nil {
		return err
	}
	if err := junction.Set(unfinished, `\??\`+target, target); err != nil {
		return errors.Join(err, os.Remove(unfinished))
	}
	// This rename fails when the name is taken, so nothing is ever replaced.
	if err := replacefile.MoveNew(unfinished, link); err != nil {
		return errors.Join(err, os.Remove(unfinished))
	}
	return nil
}

func unfinishedLink(link string) string {
	return filepath.Join(filepath.Dir(link), ".codexfold-"+filepath.Base(link)+".link")
}

// removeUnfinishedLink removes what a crash left of createNamespaceLink. That is
// an empty folder or a link; os.Remove takes nothing else.
func removeUnfinishedLink(link string) error {
	if err := replacefile.Remove(unfinishedLink(link)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

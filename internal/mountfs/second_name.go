package mountfs

import (
	"errors"
	"os"
	"path"
	"syscall"
)

// Link gives a file a second name, as a hard link does, and never replaces what is
// there. Some programs put a finished file in its place this way. A folded file
// can have one name only.
func (f *Filesystem) Link(oldName, newName string) syscall.Errno {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	defer f.beginIO()()
	oldPath, newPath := cleanPath(oldName), cleanPath(newName)
	if !f.canonical || !namespaceFilePath(oldPath) || !namespaceFilePath(newPath) || fskitOpenUnlinkPath(newPath) {
		return syscall.EPERM
	}
	attribute, errno := f.getattr(oldPath)
	if errno != 0 {
		return errno
	}
	if _, errno := f.getattr(newPath); errno == 0 {
		return syscall.EEXIST
	} else if errno != syscall.ENOENT {
		return errno
	}
	f.mu.Lock()
	_, folded := f.paths[oldPath]
	takesPlace := f.takesPlaceLocked(oldPath, newPath)
	source, target := nativePathFromRoot(f.nativeRoot, oldPath), nativePathFromRoot(f.nativeRoot, newPath)
	f.mu.Unlock()
	// A file without an identity could not be told from another after a crash.
	if folded || attribute.Mode&syscall.S_IFMT != syscall.S_IFREG || attribute.ObjectID == "" {
		return syscall.EPERM
	}
	// A compressed session in the store is empty under every name but its own.
	if err := f.restoreFoldedNative(source); err != nil {
		return errnoFor(err)
	}
	if takesPlace {
		return f.importNative(oldPath, newPath, linkNative, true)
	}
	if err := linkNative(source, target); err != nil {
		return errnoFor(err)
	}
	f.bumpDirectoryGeneration(path.Dir(newPath))
	f.bumpNamespaceVersion()
	return 0
}

// takesPlaceLocked reports whether a file that gets the name newPath takes the
// place of a folded one, or of one that was deleted.
func (f *Filesystem) takesPlaceLocked(oldPath, newPath string) bool {
	_, folded := f.paths[newPath]
	_, deleted := f.retained[newPath]
	return folded || deleted || f.namespaceReplacementTargetLocked(newPath) || f.managedNamespace.Native[oldPath]
}

func linkNative(source, target string) error {
	err := os.Link(source, target)
	if errors.Is(err, os.ErrExist) {
		return syscall.EBUSY // what was deleted is still being removed
	}
	return err
}

// sameFile reports whether the file with this identity is at path.
func sameFile(path, identity string) bool {
	info, err := os.Lstat(path)
	return err == nil && identity != "" && fileObjectIdentity(info) == identity
}

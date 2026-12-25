package vfs

import (
	"fmt"
	"os"
	"time"
)

// KeepAttributes gives the session the permissions and the modification time
// of the file it was folded from: folding changes how a file is stored, not
// when it was last written.
func (s *Session) KeepAttributes(original os.FileInfo) error {
	return copyAttributes(s.MetadataPath(), original)
}

func copyAttributes(path string, from os.FileInfo) error {
	// Permissions last: a read-only file takes no other change on Windows.
	if err := os.Chtimes(path, time.Time{}, from.ModTime()); err != nil {
		return fmt.Errorf("keep the modification time: %w", err)
	}
	if err := os.Chmod(path, from.Mode().Perm()); err != nil {
		return fmt.Errorf("keep the permissions: %w", err)
	}
	return nil
}

// copySessionAttributes is copyAttributes for a file that takes over from the
// one that now carries the session's attributes.
func (s *Session) copySessionAttributes(path string) error {
	current, err := os.Stat(s.MetadataPath())
	if err != nil {
		return err
	}
	return copyAttributes(path, current)
}

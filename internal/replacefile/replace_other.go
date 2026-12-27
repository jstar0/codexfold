//go:build !windows

package replacefile

import "os"

// Replace puts source in the place of target in one step.
func Replace(source, target string) error { return os.Rename(source, target) }

// Read reads a file that others replace with Replace.
func Read(path string) ([]byte, error) { return os.ReadFile(path) }

// Open opens a file to read that others replace with Replace.
func Open(path string) (*os.File, error) { return os.Open(path) }

// Remove deletes a file.
func Remove(path string) error { return os.Remove(path) }

// WhileBusy tries again for a moment on Windows, where a file cannot be looked at
// while it is replaced.
func WhileBusy(attempt func() error) error { return attempt() }

// Move renames a file or a folder.
func Move(source, target string) error { return os.Rename(source, target) }

//go:build !windows

package mountfs

import "os"

// openNative opens a file that is not folded.
func openNative(path string, flags int) (*os.File, error) { return os.OpenFile(path, flags, 0o600) }

func syncNative(file *os.File) error { return file.Sync() }

func renameNative(source, target string) error { return os.Rename(source, target) }

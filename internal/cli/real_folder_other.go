//go:build !windows

package cli

import "path/filepath"

// realFolder returns the path of an existing folder without links.
func realFolder(path string) (string, error) { return filepath.EvalSymlinks(path) }

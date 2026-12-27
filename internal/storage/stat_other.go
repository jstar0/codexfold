//go:build !windows

package storage

import "os"

// Lstat is os.Lstat with what FileMetadataUnchanged and MetadataSettled need.
func Lstat(path string) (os.FileInfo, error) { return os.Lstat(path) }

func statFollowing(path string) (os.FileInfo, error) { return os.Stat(path) }

func sameFile(a, b os.FileInfo) bool { return os.SameFile(a, b) }

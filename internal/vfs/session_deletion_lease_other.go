//go:build !windows

package vfs

import "os"

func (s *sessionDeletionStoreRoot) openWriterLease(_, relative string) (*os.File, error) {
	return s.root.OpenFile(relative, os.O_RDWR, 0)
}

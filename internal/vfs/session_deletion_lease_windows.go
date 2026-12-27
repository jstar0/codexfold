package vfs

import "os"

// The session's folder is renamed while its lease is held, so the lease is opened
// under a name outside that folder. The caller checks that it is the same file.
func (s *sessionDeletionStoreRoot) openWriterLease(path, _ string) (*os.File, error) {
	return openWriterLeaseFile(path, false)
}

package vfs

import (
	"os"
	"slices"
	"strings"
)

// writerLeaseAliasPrefix starts the second name that a session's writer lease
// has on Windows while it is opened. A crash can leave that name
// behind. It is never session state.
const writerLeaseAliasPrefix = ".codexfold-writer-"

func isLeftoverWriterLease(entry os.DirEntry) bool {
	return entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), writerLeaseAliasPrefix)
}

// readSessionEntries lists the folder of the managed sessions.
func readSessionEntries(directory *os.File) ([]os.DirEntry, error) {
	entries, err := directory.ReadDir(-1)
	return slices.DeleteFunc(entries, isLeftoverWriterLease), err
}

//go:build !darwin && !linux

package vfs

import (
	"os"
	"time"

	"github.com/jstar0/codexfold/internal/storage"
)

// fileChangeTime needs an info from storage.Lstat. Without a change time,
// unchanged files are hashed again.
func fileChangeTime(info os.FileInfo) (time.Time, bool) { return storage.FileChangeInstant(info) }

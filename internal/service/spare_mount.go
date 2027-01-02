package service

import (
	"path/filepath"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
)

// SpareUse says since when the sessions are mounted without the FSKit extension,
// and what was wrong with that last.
type SpareUse struct {
	Since  time.Time
	Reason string
}

// SpareSocketPath is where the backend waits for a spare mount.
func SpareSocketPath(resourcePath string) string {
	return filepath.Join(filepath.Clean(resourcePath), mountid.SpareSocketName)
}

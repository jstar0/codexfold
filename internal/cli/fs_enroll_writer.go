package cli

import (
	"context"
	"path/filepath"
	"runtime"

	"github.com/jstar0/codexfold/internal/codex"
)

var enrollmentWriterProbe = detectEnrollmentWriters

// filesystemMigrationWriterProbe is kept injectable so migration tests can
// exercise the destructive boundary without depending on what the host has open.
var filesystemMigrationWriterProbe = probeFilesystemMigrationWriter

func probeFilesystemMigrationWriter(ctx context.Context, session codex.Session, aliases ...string) (bool, error) {
	sessions := []codex.Session{session}
	for _, alias := range aliases {
		if alias != "" && filepath.Clean(alias) != filepath.Clean(session.RolloutPath) {
			sessions = append(sessions, codex.Session{ID: session.ID, RolloutPath: alias})
		}
	}
	writers, err := enrollmentWriterProbe(ctx, sessions)
	if err != nil {
		return false, err
	}
	return writers[session.ID], nil
}

// nativeFileUsers lists the paths under which writers of one native file are
// found. lsof names a file by the path it was opened with, so it needs both.
// On Linux and Windows the native file answers for both, because the daemon
// has it open for everybody who writes through the mount. The visible path must
// stay out there: probing opens the file, and the daemon does not fold one that
// is in use.
func nativeFileUsers(id, visible, native string) []codex.Session {
	users := []codex.Session{{ID: id, RolloutPath: native}}
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" {
		users = append(users, codex.Session{ID: id, RolloutPath: visible})
	}
	return users
}

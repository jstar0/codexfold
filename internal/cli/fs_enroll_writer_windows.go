package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jstar0/codexfold/internal/codex"
	"golang.org/x/sys/windows"
)

// detectEnrollmentWriters asks Windows for each file without agreeing to share
// it for writing, which fails while anyone has it open to write. Readers do not
// get in the way. A program that opens the file for writing in the instant the
// question is asked is not turned away: the mount tries such an open again.
func detectEnrollmentWriters(ctx context.Context, sessions []codex.Session) (map[string]bool, error) {
	writers := make(map[string]bool)
	for _, session := range sessions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		written, err := openForWriting(session.RolloutPath)
		if err != nil {
			return nil, fmt.Errorf("native writer probe: %w", err)
		}
		if written {
			writers[session.ID] = true
		}
	}
	return writers, nil
}

func openForWriting(path string) (bool, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, 0, 0)
	switch {
	case err == nil:
		return false, windows.CloseHandle(handle)
	case errors.Is(err, windows.ERROR_SHARING_VIOLATION):
		return true, nil
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND), errors.Is(err, windows.ERROR_PATH_NOT_FOUND):
		// Nobody writes to a file that is gone.
		return false, nil
	default:
		return false, err
	}
}

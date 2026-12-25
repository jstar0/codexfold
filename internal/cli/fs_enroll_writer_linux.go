package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/jstar0/codexfold/internal/codex"
	"golang.org/x/sys/unix"
)

// detectEnrollmentWriters asks the kernel about each file. Reading /proc could
// not answer this: an ordinary user may not look into every process, not even
// into all of their own.
func detectEnrollmentWriters(ctx context.Context, sessions []codex.Session) (map[string]bool, error) {
	writers := make(map[string]bool)
	for _, session := range sessions {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		open, err := openForWriting(session.RolloutPath)
		if err != nil {
			return nil, fmt.Errorf("cannot tell whether %s is being written: %w", session.RolloutPath, err)
		}
		if open {
			writers[session.ID] = true
		}
	}
	return writers, nil
}

// openForWriting reports whether any process has the file at path open for
// writing. The kernel grants a read lease only while nobody does, and it counts
// other users, containers and memory mappings too. The lease is given back at
// once; a program that opens the file for writing in between waits that long.
//
// Only the owner of a file may ask. A file of somebody else counts as being
// written, so it stays as it is without holding up the others.
func openForWriting(path string) (bool, error) {
	var file int
	err := retryInterrupted(func() (err error) {
		file, err = unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		return err
	})
	switch {
	case errors.Is(err, unix.ENOENT):
		return false, nil
	case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return true, nil
	case err != nil:
		return false, err
	}
	defer unix.Close(file)
	lease := func(kind int) error {
		return retryInterrupted(func() error {
			_, err := unix.FcntlInt(uintptr(file), unix.F_SETLEASE, kind)
			return err
		})
	}
	err = lease(unix.F_RDLCK)
	switch {
	case err == nil:
		// Not left to Close: a child process that is just starting may still
		// share the descriptor, and the lease with it.
		return false, lease(unix.F_UNLCK)
	case errors.Is(err, unix.EAGAIN), errors.Is(err, unix.EACCES), errors.Is(err, unix.EPERM):
		return true, nil
	case errors.Is(err, unix.EINVAL):
		return false, errors.New("this disk does not support file leases, or fs.leases-enable is 0")
	default:
		return false, err
	}
}

func retryInterrupted(call func() error) error {
	for {
		if err := call(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

//go:build !windows

package codexconfig

import "golang.org/x/sys/unix"

func writable(directory string) bool { return unix.Access(directory, unix.W_OK) == nil }

//go:build !darwin

package service

import (
	"context"
	"errors"
)

// MountSpare is for macOS, where the usual mount depends on an extension that the
// system may refuse to start.
func MountSpare(context.Context, string, string) error { return errors.ErrUnsupported }

// IsSpareMount tells whether mountPoint is mounted without the extension of macOS.
func IsSpareMount(string) bool { return false }

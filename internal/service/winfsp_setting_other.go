//go:build !windows

package service

import (
	"errors"
	"io"
)

// Only the mount on Windows depends on a setting of the system.

func AllowMounts(io.Writer) (bool, error)    { return false, nil }
func RestoreMountSetting(io.Writer) error    { return nil }
func ChangeWinFspSetting(bool, string) error { return errors.New("there is no WinFsp on this system") }

// MissingDriver names the driver that has to be installed first, or nothing.
func MissingDriver() string { return "" }

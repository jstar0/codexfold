//go:build !windows

package service

import (
	"errors"
	"io"
)

// Only the mount on Windows depends on a setting of the system.

func AllowMounts(io.Writer) error         { return nil }
func RestoreMountSetting(io.Writer) error { return nil }
func ChangeWinFspSetting(bool) error      { return errors.New("there is no WinFsp on this system") }

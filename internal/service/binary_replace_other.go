//go:build !windows

package service

import "os"

// companionPrograms are installed next to the service program.
var companionPrograms []string

func replaceServiceBinary(source string, target string) error {
	return os.Rename(source, target)
}

func replaceStoppedBinary(source string, target string) error { return os.Rename(source, target) }

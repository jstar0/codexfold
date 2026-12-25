//go:build windows

package prune

import "github.com/jstar0/codexfold/internal/replacefile"

func replaceStateFile(source string, target string) error {
	return replacefile.Replace(source, target)
}

func syncStateDirectory(string) error {
	return nil
}

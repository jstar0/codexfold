package service

import (
	"errors"
	"os"

	"github.com/jstar0/codexfold/internal/dirsync"
)

func syncServiceDirectory(path string) error {
	directory, err := os.Open(path)
	if err != nil {
		return err
	}
	syncErr := dirsync.Sync(directory)
	closeErr := directory.Close()
	return errors.Join(syncErr, closeErr)
}

//go:build linux || windows

package service

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Whoever asks for it must not take nothing for an end.
func TestEndHangingSaysWhenNothingWasEnded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.lock")
	other := os.Getppid()
	if err := EndHanging(path, other); !errors.Is(err, ErrNotTheService) {
		t.Errorf("without a service: %v", err)
	}
	lock, err := AcquireProcessLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := EndHanging(path, other); !errors.Is(err, ErrNotTheService) {
		t.Errorf("another process is the service: %v", err)
	}
	if err := lock.file.Truncate(0); err != nil {
		t.Fatal(err)
	}
	if err := EndHanging(path, other); err == nil || errors.Is(err, ErrNotTheService) {
		t.Errorf("the lock names nobody: %v", err)
	}
}

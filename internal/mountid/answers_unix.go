//go:build darwin || linux

package mountid

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func listen(Own) (end func(), err error) { return func() {}, nil }

// Answers reports whether the mount at mountPoint still answers. When it does
// not, nothing in the mount may be touched.
func Answers(mountPoint string, timeout time.Duration) error {
	if mount := own.Load(); mount != nil && filepath.Clean(mountPoint) == mount.MountPoint {
		return nil
	}
	answered, giveUp, err := Ask(mountPoint)
	if err != nil {
		return err
	}
	select {
	case <-answered:
		return nil
	case <-time.After(timeout):
		giveUp()
		return fmt.Errorf("%w within %s", ErrSilent, timeout)
	}
}

// Ask asks the mount at mountPoint for a file and does not wait. answered is
// closed when it has answered.
//
// A program that reads from a mount whose extension or service hangs waits
// inside the system, and may not even be able to end. So another program asks, and is left behind when
// nobody answers. It asks for a name that is new every time, because the system
// answers by itself what was asked before.
func Ask(mountPoint string) (answered <-chan struct{}, giveUp func(), err error) {
	name := fmt.Sprintf(".codexfold-%d-%d", os.Getpid(), time.Now().UnixNano())
	command := exec.Command("stat", filepath.Join(mountPoint, name))
	if err := command.Start(); err != nil {
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = command.Wait() // There is no such file. That is an answer too.
		close(done)
	}()
	return done, func() { _ = command.Process.Kill() }, nil
}

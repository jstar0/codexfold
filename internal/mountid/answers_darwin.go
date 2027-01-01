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
//
// A program that reads from a mount whose extension hangs waits inside the
// system, and cannot even end. So another program asks, and is left behind when
// nobody answers. It asks for a name that is new every time, because the system
// answers by itself what was asked before.
func Answers(mountPoint string, timeout time.Duration) error {
	if mount := own.Load(); mount != nil && filepath.Clean(mountPoint) == mount.MountPoint {
		return nil
	}
	name := fmt.Sprintf(".codexfold-%d-%d", os.Getpid(), time.Now().UnixNano())
	command := exec.Command("/usr/bin/stat", filepath.Join(mountPoint, name))
	if err := command.Start(); err != nil {
		return err
	}
	answered := make(chan struct{})
	go func() {
		_ = command.Wait() // There is no such file. That is an answer too.
		close(answered)
	}()
	select {
	case <-answered:
		return nil
	case <-time.After(timeout):
		_ = command.Process.Kill()
		return fmt.Errorf("the mount did not answer within %s", timeout)
	}
}

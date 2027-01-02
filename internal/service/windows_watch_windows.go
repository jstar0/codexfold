package service

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/windows"
)

// windowsWatch watches over the service that runs as process pid.
func windowsWatch(definition WindowsDefinition, pid int, log func(string, ...any)) *HangingWatch {
	mount, store := definition.argument("--mount"), definition.argument("--store")
	limit, _ := time.ParseDuration(definition.argument("--silence-limit"))
	return &HangingWatch{
		Limit:       limit,
		Mounted:     func() (bool, error) { return mountid.Listens(mount) },
		Ask:         func() (<-chan bool, func(), error) { return askWindowsMount(definition.Program, mount) },
		Transferred: func() (uint64, bool) { return ProcessTransferred(pid) },
		Processor:   func() time.Duration { return ProcessorTime(pid) },
		OpenFile:    func() (string, error) { return OpenFileInMount(mount) },
		End:         func() error { return EndHanging(filepath.Join(store, "fs", "service.lock"), pid) },
		RecordPath:  filepath.Join(store, "fs", "service-hangs.json"),
		Event:       func(text string) { log("%s", text) },
	}
}

// askWindowsMount asks the service itself first, and then the mount. A program
// that waits for the mount of a service that hangs cannot be ended, so another
// program asks there and not this one. Nothing is left of the mount of a service
// that is gone. So false means that this one has no mount yet.
func askWindowsMount(program, mount string) (answered <-chan bool, giveUp func(), err error) {
	done, gone := make(chan bool, 1), make(chan struct{})
	go func() {
		// That the service answers here says nothing about its mount.
		if err := mountid.Answers(mount, 24*time.Hour); err != nil {
			present, presentErr := false, error(nil)
			if !errors.Is(err, mountid.ErrNoMountYet) {
				present, presentErr = MountPresent(mount)
			}
			if presentErr == nil && !present {
				done <- false
				return
			}
		}
		select {
		case <-gone:
			return
		default:
		}
		name := ".codexfold-absent-" + strconv.FormatInt(time.Now().UnixNano(), 36)
		command := exec.Command(program, "fs", "look", filepath.Join(mount, name))
		command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
		if command.Start() != nil {
			done <- true // It is not known, so nothing is done.
			return
		}
		ended := make(chan struct{})
		go func() {
			_ = command.Wait()
			close(ended)
		}()
		select {
		case <-ended:
			done <- true
		case <-gone:
			_ = command.Process.Kill()
		}
	}()
	return done, sync.OnceFunc(func() { close(gone) }), nil
}

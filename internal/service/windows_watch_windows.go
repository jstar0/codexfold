package service

import (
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
		Limit:      limit,
		Mounted:    func() (bool, error) { return mountid.Listens(mount) },
		Ask:        func() (<-chan struct{}, func(), error) { return askWindowsMount(definition.Program, mount) },
		Progress:   func() string { return ProcessProgress(pid) },
		Processor:  func() time.Duration { return ProcessorTime(pid) },
		OpenFile:   func() (string, error) { return OpenFileInMount(mount) },
		End:        func() error { return EndHanging(filepath.Join(store, "fs", "service.lock"), pid) },
		RecordPath: filepath.Join(store, "fs", "service-hangs.json"),
		Event:      func(text string) { log("%s", text) },
	}
}

// askWindowsMount asks the service itself first, and then the mount. A program
// that waits for the mount of a service that hangs cannot be ended, so another
// program asks there and not this one.
func askWindowsMount(program, mount string) (answered <-chan struct{}, giveUp func(), err error) {
	done, gone := make(chan struct{}), make(chan struct{})
	go func() {
		// An error is an answer too: the service is just starting or ending.
		if mountid.Answers(mount, 24*time.Hour) != nil {
			close(done)
			return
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
			close(done) // It is not known, so nothing is done.
			return
		}
		ended := make(chan struct{})
		go func() {
			_ = command.Wait()
			close(ended)
		}()
		select {
		case <-ended:
			close(done)
		case <-gone:
			_ = command.Process.Kill()
		}
	}()
	return done, sync.OnceFunc(func() { close(gone) }), nil
}

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/jstar0/codexfold/internal/nsroots"
	"golang.org/x/sys/windows"
)

// windowsStopTimeout is how long the service may take to end by itself, the
// same as TimeoutStopSec on Linux.
var windowsStopTimeout = 30 * time.Second

// windowsReleaseTimeout is how long an ended service may take to go away. It is
// far more than removing its mount takes.
const windowsReleaseTimeout = 15 * time.Second

// startingAgain is in the log when the service ended and is started again.
const startingAgain = "starting it again in"

// RunWindowsSupervisor is what codexfold-service.exe does: run the service of
// definitionPath until it is told to stop.
func RunWindowsSupervisor(definitionPath string) (result error) {
	definition, err := readWindowsDefinition(definitionPath)
	if errors.Is(err, os.ErrNotExist) {
		// Someone deleted it by hand. The task can never do anything again.
		return deleteWindowsTask(context.Background(), strings.TrimSuffix(filepath.Base(definitionPath), ".json"))
	}
	if err != nil {
		return err
	}
	// Decided before anything is opened: the log is in fold-store, which may be
	// deleted already.
	asked := os.Remove(windowsStartRequest(definitionPath)) == nil
	if !asked && retired(definition) {
		return removeWindowsService(definition, definitionPath)
	}
	stdout, err := os.OpenFile(definition.Stdout, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer stdout.Close()
	stderr, err := os.OpenFile(definition.Stderr, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	defer stderr.Close()
	log := func(format string, values ...any) {
		_, _ = fmt.Fprintf(stderr, time.Now().UTC().Format(time.RFC3339Nano)+" supervisor: "+format+"\n", values...)
	}
	defer func() {
		if result != nil {
			log("%v", result)
		}
	}()

	name, err := windowsStopEventName(definition.Label)
	if err != nil {
		return err
	}
	stop, err := createWindowsStopEvent(name)
	if err != nil {
		return err
	}
	// The event is how others see that this process runs. It has to last until
	// the end of the process, so it is never closed.
	if err := endChildrenWithThisProcess(); err != nil {
		return err
	}

	delay := 2 * time.Second
	for {
		if err := recoverReplacedBinary(definition.Program); err != nil {
			log("%v", err)
		}
		if err := releasePredecessor(definition); err != nil {
			log("remove the mount of an earlier service: %v", err)
		}
		started := time.Now()
		stopped, err := superviseOnce(definition, stop, stdout, stderr, log)
		if stopped {
			// The program an update replaced has ended by now.
			return errors.Join(err, recoverReplacedBinary(definition.Program))
		}
		if err == nil {
			err = errors.New("ended by itself")
		}
		if time.Since(started) > 10*time.Second {
			delay = 2 * time.Second
		}
		log("the service %v; "+startingAgain+" %s", err, delay)
		if waitWindowsEvent(stop, delay) {
			return nil
		}
		delay = min(2*delay, time.Minute)
	}
}

// RemoveWindowsService takes away the installed service, which must have been
// stopped.
func RemoveWindowsService(definitionPath string) error {
	definition, err := readWindowsDefinition(definitionPath)
	if err != nil {
		return err
	}
	return removeWindowsService(definition, definitionPath)
}

// removeWindowsService takes away what the installation added: the task, the
// definition and, when nothing else is in it, their folder. The programs and
// the store are for the person to delete.
func removeWindowsService(definition WindowsDefinition, definitionPath string) error {
	// First, because without its definition nothing would try again.
	err := errors.Join(recoverReplacedBinary(definition.Program), deleteWindowsTask(context.Background(), definition.Label))
	if err != nil {
		return err
	}
	if err := os.Remove(definitionPath); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(definitionPath))
	return nil
}

// retired reports that fs namespace deactivate has given Codex its folders back.
func retired(definition WindowsDefinition) bool {
	home := definition.argument("--codex-home")
	if home == "" {
		return false
	}
	_, err := os.Stat(filepath.Join(home, nsroots.RetiredMountFile))
	return err == nil
}

// superviseOnce runs the service until it ends or stop is signaled.
func superviseOnce(definition WindowsDefinition, stop windows.Handle, stdout, stderr *os.File, log func(string, ...any)) (stopped bool, err error) {
	command := exec.Command(definition.Program, definition.Arguments...)
	command.Stdout, command.Stderr = stdout, stderr
	command.Dir = filepath.Dir(definition.Program)
	// A console nobody sees, which is needed to ask the process to end.
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP}
	if err := command.Start(); err != nil {
		return false, err
	}
	done := make(chan error, 1)
	go func() { done <- waitProcess(command, log) }()
	watching, stopWatching := context.WithCancel(context.Background())
	defer stopWatching()
	go windowsWatch(definition, command.Process.Pid, log).Run(watching)
	for {
		select {
		case err := <-done:
			return waitWindowsEvent(stop, 0), err
		default:
		}
		if waitWindowsEvent(stop, 100*time.Millisecond) {
			break
		}
	}
	stopWatching()
	asked := interruptConsoleProcess(uint32(command.Process.Pid))
	select {
	case <-done:
		return true, asked
	case <-time.After(windowsStopTimeout):
	}
	err = errors.Join(errors.New("the service did not stop in time and was ended"), asked, command.Process.Kill())
	// waitProcess removes the mount if that is what keeps it from ending. It has
	// to be gone before this process is, which is the last that looks after it.
	select {
	case <-done:
	case <-time.After(windowsReleaseTimeout):
		err = errors.Join(err, errors.New("the ended service and its mount are still there"))
	}
	return true, err
}

// interruptConsoleProcess sends what Ctrl+Break sends. It only reaches the
// process group of pid.
func interruptConsoleProcess(pid uint32) error {
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	// A process has one console at most. The supervisor has none to lose.
	_, _, _ = kernel.NewProc("FreeConsole").Call()
	if ok, _, err := kernel.NewProc("AttachConsole").Call(uintptr(pid)); ok == 0 {
		return fmt.Errorf("attach to the service: %w", err)
	}
	defer kernel.NewProc("FreeConsole").Call()
	return windows.GenerateConsoleCtrlEvent(windows.CTRL_BREAK_EVENT, pid)
}

// endChildrenWithThisProcess puts this process and all it starts into a job
// that ends with it. Otherwise a service without its supervisor would keep the
// mount, and the next one could not start.
func endChildrenWithThisProcess() error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return err
	}
	// The handle stays open on purpose: closing it ends the job.
	return windows.AssignProcessToJobObject(job, windows.CurrentProcess())
}

func windowsStopEventName(label string) (string, error) {
	sid, err := currentSID()
	if err != nil {
		return "", err
	}
	return `Global\codexfold-stop-` + label + "-" + sid, nil
}

func createWindowsStopEvent(name string) (windows.Handle, error) {
	pointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	event, err := windows.CreateEvent(nil, 1, 0, pointer)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(event)
		return 0, errors.New("the service is already running")
	}
	return event, err
}

// signalWindowsSupervisor reports whether a supervisor runs and, if asked to,
// tells it to stop.
func signalWindowsSupervisor(name string, stop bool) (bool, error) {
	pointer, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return false, err
	}
	event, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, pointer)
	if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(event)
	if stop {
		return true, windows.SetEvent(event)
	}
	return true, nil
}

func waitWindowsEvent(event windows.Handle, timeout time.Duration) bool {
	result, _ := windows.WaitForSingleObject(event, uint32(timeout.Milliseconds()))
	return result == windows.WAIT_OBJECT_0
}

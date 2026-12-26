package service

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A process that serves a mount and reads through that mount cannot end while
// the read waits for an answer: its thread waits for the mount, and WinFsp keeps
// the mount until the process is gone. The process then has an exit code but
// never goes away, and every program that asks Windows about its volumes hangs.
// WinFsp ends the mount when it is told to through the handle of the volume,
// which the process still holds.

// winFspStop is FSP_FSCTL_STOP of WinFsp, for FILE_DEVICE_FILE_SYSTEM (9).
const winFspStop = 9<<16 | (0x800+'S')<<2

const (
	stillActive                = 259
	fileFsDeviceInformation    = 4
	fileDeviceDiskFileSystem   = 8
	largestHandleLookedAt      = 1 << 16
	endedProcessLookupInterval = 500 * time.Millisecond
)

var queryVolumeInformationFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryVolumeInformationFile")

// waitProcess waits for command and ends its mount when that keeps it from ending.
func waitProcess(command *exec.Cmd, log func(string, ...any)) error {
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	ended := false
	for {
		select {
		case err := <-done:
			return err
		case <-time.After(endedProcessLookupInterval):
		}
		// One interval is left for an ordinary end.
		if ended {
			if err := releaseMount(uint32(command.Process.Pid)); err != nil {
				log("the service ended, but its mount did not: %v", err)
			} else {
				log("the service ended in the middle of a read; its mount was removed")
			}
		}
		ended = hasEnded(uint32(command.Process.Pid))
	}
}

// releasePredecessor ends the mount of an earlier service that could not go away
// because its supervisor ended with it.
func releasePredecessor(definition WindowsDefinition) error {
	lock, err := InspectProcessLock(filepath.Join(definition.argument("--store"), "fs", "service.lock"))
	if err != nil || !lock.Held || !hasEnded(uint32(lock.PID)) {
		return err
	}
	return releaseMount(uint32(lock.PID))
}

// waitPredecessorGone makes sure that a service whose supervisor was ended, as
// the Task Scheduler does, does not stay behind with its mount.
func waitPredecessorGone(ctx context.Context, definition WindowsDefinition) error {
	started := time.Now()
	for {
		lock, err := InspectProcessLock(filepath.Join(definition.argument("--store"), "fs", "service.lock"))
		if err != nil || !lock.Held {
			return err
		}
		waited := time.Since(started)
		switch ended := hasEnded(uint32(lock.PID)); {
		case !ended && waited > 2*endedProcessLookupInterval:
			return nil // Started by hand, so it is not this service.
		case ended && waited > windowsReleaseTimeout:
			return errors.Join(errors.New("the ended service and its mount are still there"), releaseMount(uint32(lock.PID)))
		case ended && waited > endedProcessLookupInterval:
			_ = releaseMount(uint32(lock.PID))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// hasEnded reports whether the process has an exit code.
func hasEnded(pid uint32) bool {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(process)
	var code uint32
	return windows.GetExitCodeProcess(process, &code) == nil && code != stillActive
}

// releaseMount ends the WinFsp volumes that an ended process still holds.
func releaseMount(pid uint32) error {
	process, err := windows.OpenProcess(windows.PROCESS_DUP_HANDLE, false, pid)
	if err != nil {
		return fmt.Errorf("open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(process)
	found := false
	for value := windows.Handle(4); value < largestHandleLookedAt; value += 4 {
		var handle windows.Handle
		if windows.DuplicateHandle(process, value, windows.CurrentProcess(), &handle, 0, false, windows.DUPLICATE_SAME_ACCESS) != nil {
			continue
		}
		if isFilesystemVolume(handle) {
			var returned uint32
			if stopErr := windows.DeviceIoControl(handle, winFspStop, nil, 0, nil, 0, &returned, nil); stopErr != nil {
				err = errors.Join(err, fmt.Errorf("stop the volume: %w", stopErr))
			} else {
				found = true
			}
		}
		_ = windows.CloseHandle(handle)
	}
	if err == nil && !found {
		return errors.New("it holds no WinFsp volume")
	}
	return err
}

// isFilesystemVolume tells the volume of a filesystem from an ordinary file. The
// answer comes from Windows itself, so it does not wait for any filesystem.
func isFilesystemVolume(handle windows.Handle) bool {
	if kind, err := windows.GetFileType(handle); err != nil || kind != windows.FILE_TYPE_DISK {
		return false
	}
	var status windows.IO_STATUS_BLOCK
	var device struct{ kind, characteristics uint32 }
	result, _, _ := queryVolumeInformationFile.Call(uintptr(handle), uintptr(unsafe.Pointer(&status)),
		uintptr(unsafe.Pointer(&device)), unsafe.Sizeof(device), fileFsDeviceInformation)
	return uint32(result) == 0 && device.kind == fileDeviceDiskFileSystem
}

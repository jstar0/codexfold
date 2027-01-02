package service

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"time"
	"unsafe"

	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/windows"
)

// CanEndHanging says whether a service that hangs is ended here. On macOS its
// supervisor does that.
const CanEndHanging = true

var queryProcessCycleTime = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryProcessCycleTime")

// ProcessProgress changes whenever process pid runs, even for a moment. It is
// empty when the system does not say.
func ProcessProgress(pid int) string {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(process)
	var cycles uint64
	if ok, _, _ := queryProcessCycleTime.Call(uintptr(process), uintptr(unsafe.Pointer(&cycles))); ok == 0 {
		return ""
	}
	return strconv.FormatUint(cycles, 10)
}

var getProcessIoCounters = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessIoCounters")

// ProcessTransferred is how many bytes process pid has read and written, from
// wherever, if the system says.
func ProcessTransferred(pid int) (bytes uint64, known bool) {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(process)
	var counters windows.IO_COUNTERS
	if ok, _, _ := getProcessIoCounters.Call(uintptr(process), uintptr(unsafe.Pointer(&counters))); ok == 0 {
		return 0, false
	}
	return counters.ReadTransferCount + counters.WriteTransferCount, true
}

// ProcessorTime is how much processor time process pid has used, as far as the
// system says.
func ProcessorTime(pid int) time.Duration {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(process)
	var created, ended, kernel, user windows.Filetime
	if windows.GetProcessTimes(process, &created, &ended, &kernel, &user) != nil {
		return 0
	}
	// In steps of 100 nanoseconds. Nanoseconds would take it for a date.
	ticks := func(value windows.Filetime) int64 { return int64(value.HighDateTime)<<32 | int64(value.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100
}

// OpenFileInMount names one program that has a file open in the mount at
// mountPoint, as its service wrote it down. It does not touch the mount.
func OpenFileInMount(mountPoint string) (string, error) {
	pids, err := mountid.ReadOpenFiles(mountPoint)
	if err != nil {
		return "", err
	}
	for _, pid := range pids {
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue // It has ended, and its file with it.
		}
		name := "a program"
		if err == nil {
			buffer := make([]uint16, windows.MAX_LONG_PATH)
			size := uint32(len(buffer))
			if windows.QueryFullProcessImageName(process, 0, &buffer[0], &size) == nil {
				name = filepath.Base(windows.UTF16ToString(buffer[:size]))
			}
			_ = windows.CloseHandle(process)
		}
		return fmt.Sprintf("%s (process %d)", name, pid), nil
	}
	return "", nil
}

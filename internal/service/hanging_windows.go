package service

import (
	"strconv"
	"unsafe"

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

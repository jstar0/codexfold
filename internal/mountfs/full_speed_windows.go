//go:build !cgo

package mountfs

import (
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	setThreadInformation = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadInformation")
	fullSpeedThreads     sync.Map
)

// answerAtFullSpeed takes the calling thread out of the power saving that Windows
// 11 applies to programs without a window. With it, opening a file takes four
// times as long, and the program that waits for the answer is slowed down too.
// Every operation runs on one of the few threads of WinFsp, so this does not
// reach the threads that fold in the background: they keep giving way.
func answerAtFullSpeed() {
	thread := windows.GetCurrentThreadId()
	if _, done := fullSpeedThreads.LoadOrStore(thread, struct{}{}); done {
		return
	}
	const threadPowerThrottling, executionSpeed = 3, 1
	state := struct{ version, control, state uint32 }{version: 1, control: executionSpeed}
	// Windows before 10 1709 does not know this and does not slow down either.
	_, _, _ = setThreadInformation.Call(uintptr(windows.CurrentThread()), threadPowerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
}

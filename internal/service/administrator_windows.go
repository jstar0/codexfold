package service

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// RunAsAdministrator asks for permission, runs program without a window and
// returns its exit code. The error is windows.ERROR_CANCELLED when the person
// said no.
func RunAsAdministrator(program, arguments string) (uint32, error) {
	// SHELLEXECUTEINFOW
	type execute struct {
		size                              uint32
		mask                              uint32
		window                            uintptr
		verb, file, parameters, directory *uint16
		show                              int32
		instance                          uintptr
		list                              uintptr
		class                             *uint16
		key                               uintptr
		hotKey                            uint32
		icon                              uintptr
		process                           windows.Handle
	}
	const keepProcess, noQuestions = 0x40, 0x400
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(program)
	if err != nil {
		return 0, err
	}
	parameters, err := windows.UTF16PtrFromString(arguments)
	if err != nil {
		return 0, err
	}
	run := execute{mask: keepProcess | noQuestions, verb: verb, file: file, parameters: parameters, show: windows.SW_HIDE}
	run.size = uint32(unsafe.Sizeof(run))
	if ok, _, err := windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW").Call(uintptr(unsafe.Pointer(&run))); ok == 0 {
		return 0, fmt.Errorf("ask for administrator rights: %w", err)
	}
	defer windows.CloseHandle(run.process)
	if _, err := windows.WaitForSingleObject(run.process, windows.INFINITE); err != nil {
		return 0, err
	}
	var code uint32
	err = windows.GetExitCodeProcess(run.process, &code)
	return code, err
}

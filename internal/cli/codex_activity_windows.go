package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// listHostProcesses returns the names of all programs that run, the way
// codexProcessKind knows them.
func listHostProcesses(context.Context) ([]hostProcess, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("list host processes: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	var processes []hostProcess
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		processes = append(processes, hostProcess{
			id: int(entry.ProcessID), parent: int(entry.ParentProcessID),
			command: windowsProcessName(windows.UTF16ToString(entry.ExeFile[:])),
		})
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return nil, fmt.Errorf("list host processes: %w", err)
	}
	return processes, nil
}

// windowsProcessName leaves out what differs on Windows. The Codex app is called
// ChatGPT there too, and runs a codex.exe of its own.
func windowsProcessName(file string) string {
	name := strings.TrimSuffix(strings.ToLower(file), ".exe")
	if name == "chatgpt" {
		return "/ChatGPT.app/Contents/"
	}
	return name
}

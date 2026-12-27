package setup

import (
	"errors"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// codexClosed waits until the person has closed Codex. Its session folders
// change places, and Windows does not move a folder that is in use.
func (s *Setup) codexClosed() error {
	running := false
	check := func() bool {
		var err error
		running, err = codexRuns()
		return err == nil && !running
	}
	if check() || s.UI.Wait(Page{Title: s.Words.Text("closeTitle"), Text: s.Words.Text("closeText")}, check) {
		return nil
	}
	return ErrStopped
}

// codexRuns knows the same programs as codexProcessKind of the commands. The
// Codex app is called ChatGPT, and an editor runs a codex.exe of its own.
var codexRuns = func() (bool, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		switch strings.ToLower(windows.UTF16ToString(entry.ExeFile[:])) {
		case "chatgpt.exe", "codex.exe", "codex-app-server.exe", "codex_app_server.exe":
			return true, nil
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return false, err
	}
	return false, nil
}

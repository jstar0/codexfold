package desktop

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const windowNeeds = "windowNeedsWebView2"

// Prepare makes the process ready for the calls that follow. The program has
// no console of its own, so a command answers in the one it was typed in.
func Prepare() {
	const perMonitorV2, parentProcess = ^uintptr(3), ^uintptr(0)
	_, _, _ = procSetProcessDpiAwarenessContext.Call(perMonitorV2)
	if out, _ := windows.GetStdHandle(windows.STD_OUTPUT_HANDLE); out != 0 {
		return
	}
	if ok, _, _ := procAttachConsole.Call(parentProcess); ok != 0 {
		if console, err := os.OpenFile("CONOUT$", os.O_RDWR, 0); err == nil {
			os.Stdout, os.Stderr = console, console
		}
	}
}

// SystemLanguage is what this person has set Windows to.
func SystemLanguage() Language { return systemLanguage() }

func systemLanguage() Language {
	var reads string
	if languages, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(languages) > 0 {
		reads = languages[0]
	}
	clock := make([]uint16, 85)
	_, _, _ = procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&clock[0])), uintptr(len(clock)))
	return NewLanguage(reads, windows.UTF16ToString(clock))
}

func stateFolder() string {
	folder, err := windows.KnownFolderPath(windows.FOLDERID_LocalAppData, 0)
	if err != nil {
		folder = os.Getenv("LOCALAPPDATA")
	}
	return filepath.Join(folder, "CodexFold", "App")
}

func socketPath() string { return filepath.Join(stateFolder(), "app.sock") }

func openFolder(path string) {
	_ = windows.ShellExecute(0, wide("open"), wide(path), nil, nil, windows.SW_SHOWNORMAL)
}

func hideConsole(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// Start runs the app.
func Start(program string, arguments ...string) error {
	return exec.Command(program, arguments...).Start()
}

const (
	runKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	runName = "CodexFold"
)

func shortcutPath() (string, error) {
	folder, err := windows.KnownFolderPath(windows.FOLDERID_Programs, 0)
	return filepath.Join(folder, "CodexFold.lnk"), err
}

// lasting is where this program can stay: where it is.
func lasting(program string) (string, error) { return program, nil }

// Install adds the app to the Start menu and starts the tray icon at login. It
// returns everything it added.
func Install(program string) ([]string, error) {
	var added []string
	icon := filepath.Join(stateFolder(), "codexfold.ico")
	if err := writeFile(icon, iconFile()); err != nil {
		return added, err
	}
	added = append(added, icon)
	shortcut, err := shortcutPath()
	if err == nil {
		err = writeShortcut(shortcut, program, icon)
	}
	if err != nil {
		return added, fmt.Errorf("add it to the Start menu: %w", err)
	}
	added = append(added, shortcut)
	key, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if err == nil {
		defer key.Close()
		err = key.SetStringValue(runName, `"`+program+`" --hidden`)
	}
	if err != nil {
		return added, fmt.Errorf("start it at login: %w", err)
	}
	return append(added, `HKCU\`+runKey+`\`+runName), nil
}

// Remove takes away what Install added and what the app kept.
func Remove() ([]string, error) {
	var removed []string
	if key, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE); err == nil {
		defer key.Close()
		if err := key.DeleteValue(runName); err == nil {
			removed = append(removed, `HKCU\`+runKey+`\`+runName)
		} else if !errors.Is(err, registry.ErrNotExist) {
			return removed, err
		}
	}
	shortcut, err := shortcutPath()
	if err != nil {
		return removed, err
	}
	paths, err := removeAll(shortcut)
	if removed = append(removed, paths...); err != nil {
		return removed, err
	}
	// WebView2 lets go of its files a moment after the window closed.
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(250 * time.Millisecond) {
		paths, err = removeAll(stateFolder())
		if err == nil || time.Now().After(deadline) {
			_ = os.Remove(filepath.Dir(stateFolder())) // only when nothing else is in it
			return append(removed, paths...), err
		}
	}
}

// writeShortcut asks the shell for a .lnk file.
func writeShortcut(path, program, icon string) error {
	runtime.LockOSThread() // COM is ready on this thread only
	defer runtime.UnlockOSThread()
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED); err != nil && !errors.Is(err, syscall.Errno(1)) {
		return err
	}
	defer windows.CoUninitialize()
	class := windows.GUID{Data1: 0x00021401, Data4: [8]byte{0xC0, 7: 0x46}}
	link := windows.GUID{Data1: 0x000214F9, Data4: [8]byte{0xC0, 7: 0x46}}
	file := windows.GUID{Data1: 0x0000010B, Data4: [8]byte{0xC0, 7: 0x46}}
	var shortcut, saver *comObject
	const inProcess = 1
	result, _, _ := procCoCreateInstance.Call(uintptr(unsafe.Pointer(&class)), 0, inProcess, uintptr(unsafe.Pointer(&link)), uintptr(unsafe.Pointer(&shortcut)))
	if int32(result) < 0 {
		return syscall.Errno(result)
	}
	const (
		queryInterface, release                                       = 0, 2
		setDescription, setWorkingDirectory, setIconLocation, setPath = 7, 9, 17, 20
		save                                                          = 6
	)
	defer func() { _ = shortcut.call(release) }()
	err := errors.Join(
		shortcut.call(setPath, uintptr(unsafe.Pointer(wide(program)))),
		shortcut.call(setWorkingDirectory, uintptr(unsafe.Pointer(wide(filepath.Dir(program))))),
		shortcut.call(setDescription, uintptr(unsafe.Pointer(wide("CodexFold")))),
		shortcut.call(setIconLocation, uintptr(unsafe.Pointer(wide(icon))), 0),
		shortcut.call(queryInterface, uintptr(unsafe.Pointer(&file)), uintptr(unsafe.Pointer(&saver))),
	)
	if err != nil {
		return err
	}
	defer func() { _ = saver.call(release) }()
	return saver.call(save, uintptr(unsafe.Pointer(wide(path))), 1)
}

type comObject struct{ methods *[21]uintptr }

func (o *comObject) call(method int, arguments ...uintptr) error {
	result, _, _ := syscall.SyscallN(o.methods[method], append([]uintptr{uintptr(unsafe.Pointer(o))}, arguments...)...)
	if int32(result) < 0 {
		return syscall.Errno(result)
	}
	return nil
}

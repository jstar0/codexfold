package desktop

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// What the tray icon and the window share of the Windows interface.

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
	dwmapi   = windows.NewLazySystemDLL("dwmapi.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")

	procAdjustWindowRectExForDpi      = user32.NewProc("AdjustWindowRectExForDpi")
	procAppendMenu                    = user32.NewProc("AppendMenuW")
	procCloseClipboard                = user32.NewProc("CloseClipboard")
	procCreateIconFromResourceEx      = user32.NewProc("CreateIconFromResourceEx")
	procCreatePopupMenu               = user32.NewProc("CreatePopupMenu")
	procCreateWindowEx                = user32.NewProc("CreateWindowExW")
	procDefWindowProc                 = user32.NewProc("DefWindowProcW")
	procDestroyIcon                   = user32.NewProc("DestroyIcon")
	procDestroyMenu                   = user32.NewProc("DestroyMenu")
	procDestroyWindow                 = user32.NewProc("DestroyWindow")
	procDispatchMessage               = user32.NewProc("DispatchMessageW")
	procEmptyClipboard                = user32.NewProc("EmptyClipboard")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procGetDpiForWindow               = user32.NewProc("GetDpiForWindow")
	procGetMessage                    = user32.NewProc("GetMessageW")
	procGetSystemMetricsForDpi        = user32.NewProc("GetSystemMetricsForDpi")
	procIsIconic                      = user32.NewProc("IsIconic")
	procLoadCursor                    = user32.NewProc("LoadCursorW")
	procOpenClipboard                 = user32.NewProc("OpenClipboard")
	procPostMessage                   = user32.NewProc("PostMessageW")
	procPostQuitMessage               = user32.NewProc("PostQuitMessage")
	procEndMenu                       = user32.NewProc("EndMenu")
	procRegisterClassEx               = user32.NewProc("RegisterClassExW")
	procRegisterWindowMessage         = user32.NewProc("RegisterWindowMessageW")
	procSendMessage                   = user32.NewProc("SendMessageW")
	procSetClipboardData              = user32.NewProc("SetClipboardData")
	procSetForegroundWindow           = user32.NewProc("SetForegroundWindow")
	procSetMenuDefaultItem            = user32.NewProc("SetMenuDefaultItem")
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetWindowPos                  = user32.NewProc("SetWindowPos")
	procShowWindow                    = user32.NewProc("ShowWindow")
	procTrackPopupMenuEx              = user32.NewProc("TrackPopupMenuEx")
	procTranslateMessage              = user32.NewProc("TranslateMessage")
	procAttachConsole                 = kernel32.NewProc("AttachConsole")
	procGetUserDefaultLocaleName      = kernel32.NewProc("GetUserDefaultLocaleName")
	procGlobalAlloc                   = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                    = kernel32.NewProc("GlobalFree")
	procGlobalLock                    = kernel32.NewProc("GlobalLock")
	procGlobalUnlock                  = kernel32.NewProc("GlobalUnlock")
	procShellNotifyIcon               = shell32.NewProc("Shell_NotifyIconW")
	procGetSaveFileName               = comdlg32.NewProc("GetSaveFileNameW")
	procDwmSetWindowAttribute         = dwmapi.NewProc("DwmSetWindowAttribute")
	procCreateSolidBrush              = gdi32.NewProc("CreateSolidBrush")
	procCoCreateInstance              = ole32.NewProc("CoCreateInstance")
)

const (
	wmDestroy        = 0x0002
	wmSize           = 0x0005
	wmMove           = 0x0003
	wmSetFocus       = 0x0007
	wmQueryEndSess   = 0x0011
	wmEndSession     = 0x0016
	wmClose          = 0x0010
	wmSettingChange  = 0x001A
	wmGetMinMaxInfo  = 0x0024
	wmContextMenu    = 0x007B
	wmSetIcon        = 0x0080
	wmDpiChanged     = 0x02E0
	wmThemeChanged   = 0x031A
	wmDwmColorChange = 0x0320
	wmUser           = 0x0400
	wmApp            = 0x8000

	wsOverlappedWindow = 0x00CF0000
	useDefaultPosition = 0x80000000
	swpNoZOrder        = 0x0004
	swpNoActivate      = 0x0010
	swpNoMove          = 0x0002
	swShow             = 5
	swRestore          = 9
)

type point struct{ X, Y int32 }

type rect struct{ Left, Top, Right, Bottom int32 }

type windowMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   point
	Private uint32
}

type windowClass struct {
	Size       uint32
	Style      uint32
	Proc       uintptr
	ClassExtra int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSmall  uintptr
}

func wide(text string) *uint16 {
	value, err := windows.UTF16PtrFromString(text)
	if err != nil { // a zero byte
		value = new(uint16)
	}
	return value
}

// newWindow makes a window that is not shown yet.
func newWindow(class, title string, style uintptr, background uintptr, proc func(window uintptr, message uint32, wParam, lParam uintptr) uintptr) (uintptr, error) {
	var instance windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &instance)
	const arrow = 32512
	cursor, _, _ := procLoadCursor.Call(0, arrow)
	definition := windowClass{Proc: windows.NewCallback(func(window, message, wParam, lParam uintptr) uintptr {
		return proc(window, uint32(message), wParam, lParam)
	}), Instance: instance, Cursor: cursor, Background: background, ClassName: wide(class)}
	definition.Size = uint32(unsafe.Sizeof(definition))
	if ok, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&definition))); ok == 0 {
		return 0, err
	}
	window, _, err := procCreateWindowEx.Call(0, uintptr(unsafe.Pointer(wide(class))), uintptr(unsafe.Pointer(wide(title))), style,
		useDefaultPosition, useDefaultPosition, useDefaultPosition, useDefaultPosition, 0, 0, uintptr(instance), 0)
	if window == 0 {
		return 0, err
	}
	return window, nil
}

// messages runs until PostQuitMessage.
func messages() {
	var message windowMessage
	for {
		more, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
		if int32(more) <= 0 {
			return
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&message)))
		_, _, _ = procDispatchMessage.Call(uintptr(unsafe.Pointer(&message)))
	}
}

// iconOf turns a PNG into an icon.
func iconOf(png []byte, size int) uintptr {
	const version = 0x00030000
	icon, _, _ := procCreateIconFromResourceEx.Call(uintptr(unsafe.Pointer(&png[0])), uintptr(len(png)), 1, version, uintptr(size), uintptr(size), 0)
	return icon
}

func smallIconSize(dpi uintptr) int {
	const smallIconWidth = 49
	size, _, _ := procGetSystemMetricsForDpi.Call(smallIconWidth, dpi)
	return max(int(size), 16)
}

// pointerAt is a pointer Windows passed as a number.
func pointerAt(address uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&address))
}

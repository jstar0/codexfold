package desktop

import (
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"github.com/wailsapp/go-webview2/pkg/edge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// The page is shown by WebView2, which is part of Windows 11 and comes to
// Windows 10 with Edge.

type windowsHost struct {
	mu     sync.Mutex
	queue  []func()
	window uintptr
	web    *edge.Chromium
	loaded bool
	icons  [2]uintptr
	least  float64 // the lowest the page may be; 0 is the usual
}

func newHost() (host, int) {
	if version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString(""); err != nil || version == "" {
		return nil, windowNoWebKit
	}
	return &windowsHost{}, 0
}

func (h *windowsHost) post(what func()) {
	h.mu.Lock()
	h.queue = append(h.queue, what)
	window := h.window
	h.mu.Unlock()
	if window != 0 {
		_, _, _ = procPostMessage.Call(window, wmApp, 0, 0)
	}
}

func (h *windowsHost) run(document string, height float64, received func(string)) error {
	background, _, _ := procCreateSolidBrush.Call(uintptr(map[bool]uint32{true: 0x202020, false: 0xF3F3F3}[appsAreDark()]))
	window, err := newWindow("CodexFoldWindow", "CodexFold", wsOverlappedWindow, background, h.received)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.window = window
	h.mu.Unlock()
	dpi, _, _ := procGetDpiForWindow.Call(window)
	scale := float64(dpi) / 96 * textScale()
	size := h.frame(windowWidth*scale, height*scale, dpi)
	_, _, _ = procSetWindowPos.Call(window, 0, 0, 0, uintptr(size.X), uintptr(size.Y), swpNoMove|swpNoZOrder|swpNoActivate)
	h.setIcons(dpi)

	web := edge.NewChromium()
	web.DataPath = filepath.Join(stateFolder(), "WebView2")
	web.SetErrorCallback(func(err error) {
		_, _ = fmt.Fprintln(os.Stderr, "WebView2:", err)
		os.Exit(1)
	})
	web.MessageCallback = func(message string, _ *edge.ICoreWebView2, _ *edge.ICoreWebView2WebMessageReceivedEventArgs) {
		received(message)
	}
	web.NavigationCompletedCallback = func(*edge.ICoreWebView2, *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if !h.loaded {
			h.loaded = true
			h.look()
			_, _, _ = procShowWindow.Call(window, swShow)
			_ = web.Show()
			_, _, _ = procSetForegroundWindow.Call(window)
			web.Focus()
		}
	}
	web.Embed(window)
	if h.window == 0 {
		return nil // closed meanwhile
	}
	h.web = web
	// The page has to be told when the window appears and when it goes: told
	// earlier it stays blank, and told nothing it keeps working while minimized.
	if err := web.Hide(); err != nil {
		return err
	}
	settings, err := web.GetSettings()
	if err != nil {
		return err
	}
	err = errors.Join(
		settings.PutAreDefaultContextMenusEnabled(false), settings.PutAreDevToolsEnabled(false), settings.PutIsStatusBarEnabled(false),
		settings.PutIsZoomControlEnabled(false), settings.PutAreBrowserAcceleratorKeysEnabled(false),
	)
	if err != nil {
		return err
	}
	_ = web.AllowExternalDrag(false) // old versions cannot
	if controller := web.GetController().GetICoreWebView2Controller3(); controller != nil {
		// The library turns this off for its own windows.
		if err := controller.PutShouldDetectMonitorScaleChanges(true); err != nil {
			return err
		}
	}
	web.Resize()
	web.NavigateToString(document)
	messages()
	return nil
}

// frame is the outer size of a window whose inside has the given size.
func (h *windowsHost) frame(width, height float64, dpi uintptr) point {
	outer := rect{Right: int32(width), Bottom: int32(height)}
	_, _, _ = procAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&outer)), wsOverlappedWindow, 0, 0, dpi)
	return point{outer.Right - outer.Left, outer.Bottom - outer.Top}
}

func (h *windowsHost) resize(height float64) {
	if h.window == 0 {
		return
	}
	h.least = height
	dpi, _, _ := procGetDpiForWindow.Call(h.window)
	scale := float64(dpi) / 96 * textScale()
	size := h.frame(windowWidth*scale, math.Ceil(height*scale), dpi)
	_, _, _ = procSetWindowPos.Call(h.window, 0, 0, 0, uintptr(size.X), uintptr(size.Y), swpNoMove|swpNoZOrder|swpNoActivate)
}

func (h *windowsHost) setIcons(dpi uintptr) {
	small := smallIconSize(dpi)
	for kind, size := range [2]int{small, small * 2} {
		icon := iconOf(pngOf(appIcon(size)), size)
		_, _, _ = procSendMessage.Call(h.window, wmSetIcon, uintptr(kind), icon)
		if h.icons[kind] != 0 {
			_, _, _ = procDestroyIcon.Call(h.icons[kind])
		}
		h.icons[kind] = icon
	}
}

func (h *windowsHost) received(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case wmApp:
		h.mu.Lock()
		queue := h.queue
		h.queue = nil
		h.mu.Unlock()
		for _, one := range queue {
			one()
		}
	case wmSize:
		if h.web == nil {
			break
		}
		const minimized = 1
		if wParam == minimized {
			_ = h.web.Hide()
		} else if h.web.Resize(); h.loaded {
			_ = h.web.Show()
		}
	case wmMove:
		if h.web != nil {
			_ = h.web.NotifyParentWindowPositionChanged()
		}
	case wmSetFocus:
		if h.web != nil && h.loaded {
			h.web.Focus()
		}
	case wmGetMinMaxInfo:
		type minMax struct{ Reserved, MaxSize, MaxPosition, MinTrack, MaxTrack point }
		dpi, _, _ := procGetDpiForWindow.Call(window)
		least := float64(windowMinHeight)
		if h.least > 0 {
			least = min(least, h.least)
		}
		(*minMax)(pointerAt(lParam)).MinTrack = h.frame(windowMinWidth*float64(dpi)/96, least*float64(dpi)/96, dpi)
	case wmDpiChanged:
		to := (*rect)(pointerAt(lParam))
		_, _, _ = procSetWindowPos.Call(window, 0, uintptr(to.Left), uintptr(to.Top), uintptr(to.Right-to.Left), uintptr(to.Bottom-to.Top), swpNoZOrder|swpNoActivate)
		h.setIcons(wParam & 0xffff)
	case wmSettingChange, wmDwmColorChange, wmThemeChanged:
		h.look()
	case wmDestroy:
		h.mu.Lock()
		h.window = 0
		h.mu.Unlock()
		_, _, _ = procPostQuitMessage.Call(0)
	default:
		result, _, _ := procDefWindowProc.Call(window, uintptr(message), wParam, lParam)
		return result
	}
	return 0
}

func appsAreDark() bool { return !usesLight("AppsUseLightTheme") }

// textScale is the person's text size, 1 to 2.25.
func textScale() float64 {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Accessibility`, registry.QUERY_VALUE)
	if err != nil {
		return 1
	}
	defer key.Close()
	percent, _, err := key.GetIntegerValue("TextScaleFactor")
	if err != nil {
		return 1
	}
	return min(max(float64(percent)/100, 1), 2.25)
}

// accents are the shades Windows' own controls use on light and dark.
func accents() (light, dark string) {
	light, dark = "#005fb8", "#60cdff"
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Explorer\Accent`, registry.QUERY_VALUE)
	if err != nil {
		return light, dark
	}
	defer key.Close()
	palette, _, err := key.GetBinaryValue("AccentPalette")
	if err != nil || len(palette) < 32 {
		return light, dark
	}
	shade := func(index int) string {
		return fmt.Sprintf("#%02x%02x%02x", palette[index*4], palette[index*4+1], palette[index*4+2])
	}
	return shade(4), shade(1)
}

// look takes the look of Windows over into the page.
func (h *windowsHost) look() {
	if h.window == 0 {
		return
	}
	dark, value := appsAreDark(), uint32(0)
	light, onDark := accents()
	colors := map[string]string{"bg": "#f3f3f3", "card": "#fbfbfb", "text": "#1b1b1b", "accent": light, "on-accent": "#fff"}
	if dark {
		value = 1
		colors = map[string]string{"bg": "#202020", "card": "#2b2b2b", "text": "#ffffff", "accent": onDark, "on-accent": "#000"}
	}
	colors["font"] = `"Segoe UI Variable Text", "Segoe UI"`
	const darkTitle = 20
	_, _, _ = procDwmSetWindowAttribute.Call(h.window, darkTitle, uintptr(unsafe.Pointer(&value)), 4)
	if h.web != nil {
		if dark {
			h.web.SetBackgroundColour(0x20, 0x20, 0x20, 255)
		} else {
			h.web.SetBackgroundColour(0xf3, 0xf3, 0xf3, 255)
		}
	}
	h.evaluate(pageCall(toWindow{Theme: &theme{System: "windows", Dark: dark, Colors: colors}}))
}

func (h *windowsHost) evaluate(script string) {
	// The page may ask before Windows calls it loaded, so do not wait for that.
	if h.web != nil && h.window != 0 {
		h.web.Eval(script)
	}
}

func (h *windowsHost) raise() {
	if h.window == 0 || !h.loaded {
		return
	}
	if small, _, _ := procIsIconic.Call(h.window); small != 0 {
		_, _, _ = procShowWindow.Call(h.window, swRestore)
	}
	_, _, _ = procSetForegroundWindow.Call(h.window)
}

func (h *windowsHost) close() {
	if h.window != 0 {
		_, _, _ = procDestroyWindow.Call(h.window)
	}
}

func (h *windowsHost) copy(text string) {
	letters, err := windows.UTF16FromString(text)
	if err != nil {
		return
	}
	if ok, _, _ := procOpenClipboard.Call(h.window); ok == 0 {
		return
	}
	defer func() { _, _, _ = procCloseClipboard.Call() }()
	_, _, _ = procEmptyClipboard.Call()
	const movable, unicodeText = 2, 13
	memory, _, _ := procGlobalAlloc.Call(movable, uintptr(len(letters)*2))
	if memory == 0 {
		return
	}
	address, _, _ := procGlobalLock.Call(memory)
	copy(unsafe.Slice((*uint16)(pointerAt(address)), len(letters)), letters)
	_, _, _ = procGlobalUnlock.Call(memory)
	if kept, _, _ := procSetClipboardData.Call(unicodeText, memory); kept == 0 {
		_, _, _ = procGlobalFree.Call(memory)
	}
}

type saveDialog struct {
	Size            uint32
	Owner           uintptr
	Instance        uintptr
	Filter          *uint16
	CustomFilter    *uint16
	CustomFilterLen uint32
	FilterIndex     uint32
	File            *uint16
	FileLen         uint32
	FileTitle       *uint16
	FileTitleLen    uint32
	InitialDir      *uint16
	Title           *uint16
	Flags           uint32
	FileOffset      uint16
	FileExtension   uint16
	DefaultExt      *uint16
	CustomData      uintptr
	Hook            uintptr
	Template        *uint16
	Reserved        uintptr
	Reserved2       uint32
	FlagsEx         uint32
}

func (h *windowsHost) savePath(title, name string) string {
	const overwritePrompt, pathMustExist, noChangeDir, hideReadOnly = 0x2, 0x800, 0x8, 0x4
	path := make([]uint16, 32768)
	fill(path, name)
	filter := windows.StringToUTF16("JSON")
	filter = append(append(filter, windows.StringToUTF16("*.json")...), 0)
	dialog := saveDialog{
		Owner: h.window, Filter: &filter[0], File: &path[0], FileLen: uint32(len(path)), Title: wide(title), DefaultExt: wide("json"),
		Flags: overwritePrompt | pathMustExist | noChangeDir | hideReadOnly,
	}
	dialog.Size = uint32(unsafe.Sizeof(dialog))
	if ok, _, _ := procGetSaveFileName.Call(uintptr(unsafe.Pointer(&dialog))); ok == 0 {
		return ""
	}
	return windows.UTF16ToString(path)
}

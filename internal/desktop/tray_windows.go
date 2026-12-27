package desktop

import (
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	trayChanged = wmApp + iota // the state or a notification is waiting
	trayCalled                 // from the icon
	trayStopped

	iconAdd, iconModify, iconDelete, iconSetFocus, iconSetVersion = 0, 1, 2, 3, 4

	hasMessage, hasIcon, hasTip, hasInfo, showTip = 0x01, 0x02, 0x04, 0x10, 0x80
	infoWarning                                   = 0x02
	infoRespectQuiet                              = 0x80

	iconSelected      = wmUser
	iconKeySelected   = wmUser + 1
	iconNoteClicked   = wmUser + 5
	personalize       = `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`
	trayWindowClass   = "CodexFoldTray"
	taskbarCreatedMsg = "TaskbarCreated"
)

type iconData struct {
	Size        uint32
	Window      uintptr
	ID          uint32
	Flags       uint32
	Callback    uint32
	Icon        uintptr
	Tip         [128]uint16
	State       uint32
	StateMask   uint32
	Info        [256]uint16
	Version     uint32
	InfoTitle   [64]uint16
	InfoFlags   uint32
	GUID        windows.GUID
	BalloonIcon uintptr
}

type windowsTray struct {
	window  uintptr
	do      func(string)
	created uint32 // the taskbar's message that it started again
	icon    uintptr
	ended   chan struct{}

	mu    sync.Mutex
	state trayState
	notes [][2]string
}

func newTray(_ Language, do func(string)) (trayIcon, error) {
	t := &windowsTray{do: do, ended: make(chan struct{}), state: trayState{Health: Unknown, Tooltip: "CodexFold"}}
	created, _, _ := procRegisterWindowMessage.Call(uintptr(unsafe.Pointer(wide(taskbarCreatedMsg))))
	t.created = uint32(created)
	// A message-only window would not hear that the taskbar started again.
	var err error
	t.window, err = newWindow(trayWindowClass, "CodexFold", 0, 0, t.received)
	return t, err
}

func (t *windowsTray) run() {
	t.add()
	messages()
}

func (t *windowsTray) post(message uint32) {
	_, _, _ = procPostMessage.Call(t.window, uintptr(message), 0, 0)
}

func (t *windowsTray) stop() {
	close(t.ended)
	t.post(trayStopped)
}

func (t *windowsTray) visible() bool { return true }

func (t *windowsTray) show(state trayState) {
	t.mu.Lock()
	t.state = state
	t.mu.Unlock()
	t.post(trayChanged)
}

func (t *windowsTray) notify(title, text string) {
	t.mu.Lock()
	t.notes = append(t.notes, [2]string{title, text})
	t.mu.Unlock()
	t.post(trayChanged)
}

func (t *windowsTray) received(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
	switch message {
	case t.created:
		t.add()
	case trayChanged:
		t.update()
	case trayStopped:
		data := t.data()
		t.tell(iconDelete, &data)
		_, _, _ = procEndMenu.Call() // an open menu would keep the program running
		_, _, _ = procPostQuitMessage.Call(0)
	case trayCalled:
		switch uint32(lParam & 0xffff) {
		case iconSelected, iconKeySelected, iconNoteClicked:
			t.do("open")
		case wmContextMenu:
			t.menu(int32(int16(wParam)), int32(int16(wParam>>16)))
		}
	case wmSettingChange, wmDpiChanged:
		t.update() // the taskbar turned light or dark, or its size changed
	case wmQueryEndSess:
		return 1
	case wmEndSession:
		if wParam != 0 {
			// Windows ends the process after this returns.
			t.do("quit")
			<-t.ended
		}
	default:
		result, _, _ := procDefWindowProc.Call(window, uintptr(message), wParam, lParam)
		return result
	}
	return 0
}

func (t *windowsTray) data() iconData {
	data := iconData{Window: t.window, ID: 1}
	data.Size = uint32(unsafe.Sizeof(data))
	return data
}

func (t *windowsTray) tell(what uintptr, data *iconData) bool {
	ok, _, _ := procShellNotifyIcon.Call(what, uintptr(unsafe.Pointer(data)))
	return ok != 0
}

func (t *windowsTray) add() {
	data := t.picture()
	data.Flags |= hasMessage
	data.Callback = trayCalled
	if t.tell(iconAdd, &data) {
		data.Version = 4
		t.tell(iconSetVersion, &data)
	}
}

// picture is the icon and its tip as they should be now.
func (t *windowsTray) picture() iconData {
	t.mu.Lock()
	state := t.state
	t.mu.Unlock()
	tint := ink
	if !usesLight("SystemUsesLightTheme") {
		tint = white
	}
	dpi, _, _ := procGetDpiForSystem.Call()
	size := smallIconSize(dpi)
	icon := iconOf(pngOf(trayMark(size, tint, state.Health)), size)
	if t.icon != 0 {
		_, _, _ = procDestroyIcon.Call(t.icon) // the taskbar has its own copy
	}
	t.icon = icon
	data := t.data()
	data.Flags = hasIcon | hasTip | showTip
	data.Icon = icon
	fill(data.Tip[:], state.Tooltip)
	return data
}

func (t *windowsTray) update() {
	data := t.picture()
	t.tell(iconModify, &data)
	t.mu.Lock()
	notes := t.notes
	t.notes = nil
	t.mu.Unlock()
	for _, note := range notes {
		data := t.data() // without words Windows takes the last one away
		data.Flags, data.InfoFlags = hasInfo, infoWarning|infoRespectQuiet
		fill(data.InfoTitle[:], note[0])
		fill(data.Info[:], note[1])
		t.tell(iconModify, &data)
	}
}

// fill copies as much of the text as fits.
func fill(into []uint16, text string) {
	letters, _ := windows.UTF16FromString(strings.ReplaceAll(text, "\x00", ""))
	copy(into[:len(into)-1], letters)
}

func usesLight(name string) bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, personalize, registry.QUERY_VALUE)
	if err != nil {
		return true
	}
	defer key.Close()
	light, _, err := key.GetIntegerValue(name)
	return err != nil || light != 0
}

func (t *windowsTray) menu(x, y int32) {
	const (
		plain, grayed, checked, separator = 0, 0x1, 0x8, 0x800
		returnCommand, rightButton        = 0x100, 0x2
	)
	t.mu.Lock()
	items := t.state.Items
	t.mu.Unlock()
	menu, _, _ := procCreatePopupMenu.Call()
	defer func() { _, _, _ = procDestroyMenu.Call(menu) }()
	standard := 0
	for index, item := range items {
		flags := uintptr(plain)
		switch {
		case item.Separator:
			flags = separator
		case item.Action == "":
			flags = grayed
		case item.Checked:
			flags = checked
		}
		if item.Action == "open" {
			standard = index + 1
		}
		_, _, _ = procAppendMenu.Call(menu, flags, uintptr(index+1), uintptr(unsafe.Pointer(wide(strings.ReplaceAll(item.Text, "&", "&&")))))
	}
	if standard != 0 {
		_, _, _ = procSetMenuDefaultItem.Call(menu, uintptr(standard), 0)
	}
	// Without this the menu stays open when the person clicks elsewhere.
	_, _, _ = procSetForegroundWindow.Call(t.window)
	chosen, _, _ := procTrackPopupMenuEx.Call(menu, returnCommand|rightButton, uintptr(x), uintptr(y), t.window, 0)
	data := t.data()
	if chosen == 0 {
		t.tell(iconSetFocus, &data)
	} else if int(chosen) <= len(items) {
		t.do(items[chosen-1].Action)
	}
}

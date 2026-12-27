package setup

import (
	"encoding/binary"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Dialog is a task dialog of Windows, which brings the system's look, its
// keyboard use and its screen reader support. One dialog shows all pages.
type Dialog struct {
	Words Words

	mu      sync.Mutex
	window  uintptr
	shown   chan struct{} // a page is on the screen
	chosen  chan bool
	closing bool
	busy    bool
	shield  bool
	kept    [][]any // what the pages point to
}

const (
	primaryButton = 100
	cancelButton  = 2 // IDCANCEL

	enableLinks     = 0x0001
	allowCancel     = 0x0008
	showMarquee     = 0x0400
	fitContent      = 0x01000000
	warningIcon     = 0xFFFF // TD_WARNING_ICON
	applicationIcon = 32512
	useIconHandle   = 0x0002
)

// Run shows the dialog, starts work beside it and returns when work is done. It
// has to be called on the first thread.
func (d *Dialog) Run(work func()) error {
	d.shown, d.chosen = make(chan struct{}, 1), make(chan bool, 1)
	d.busy = true
	taskDialog := windows.NewLazySystemDLL("comctl32.dll").NewProc("TaskDialogIndirect")
	if err := taskDialog.Find(); err != nil {
		return err
	}
	go func() {
		<-d.shown
		work()
		d.mu.Lock()
		d.closing = true
		d.mu.Unlock()
		d.send(wmClickButton, cancelButton, 0)
	}()
	first := d.page(Page{}, true)
	result, _, _ := taskDialog.Call(uintptr(unsafe.Pointer(&first[0])), 0, 0, 0)
	runtime.KeepAlive(first)
	if int32(result) < 0 {
		return windows.Errno(result)
	}
	return nil
}

// Busy implements UI.
func (d *Dialog) Busy(text string) { d.show(Page{Title: text}, true) }

// Ask implements UI.
func (d *Dialog) Ask(page Page) bool {
	d.show(page, false)
	return <-d.chosen
}

// Wait implements UI.
func (d *Dialog) Wait(page Page, done func() bool) bool {
	page.Waits = true
	d.show(page, false)
	for {
		select {
		case <-d.chosen:
			return false
		case <-time.After(500 * time.Millisecond):
			if done() {
				return true
			}
		}
	}
}

const (
	wmNavigatePage  = 0x0400 + 101
	wmClickButton   = 0x0400 + 102
	wmMarquee       = 0x0400 + 107
	wmEnableButton  = 0x0400 + 111
	wmButtonShield  = 0x0400 + 115
	notifyCreated   = 0
	notifyNavigated = 1
	notifyButton    = 2
	notifyLink      = 3
)

func (d *Dialog) show(page Page, busy bool) {
	select { // a click nobody asked for
	case <-d.chosen:
	default:
	}
	d.mu.Lock()
	d.busy, d.shield = busy, page.Shield
	d.mu.Unlock()
	config := d.page(page, busy)
	d.send(wmNavigatePage, 0, uintptr(unsafe.Pointer(&config[0])))
	<-d.shown
	runtime.KeepAlive(config)
}

func (d *Dialog) send(message, wParam, lParam uintptr) {
	d.mu.Lock()
	window := d.window
	d.mu.Unlock()
	_, _, _ = sendMessage.Call(window, message, wParam, lParam)
}

var (
	user32      = windows.NewLazySystemDLL("user32.dll")
	sendMessage = user32.NewProc("SendMessageW")
	loadIcon    = user32.NewProc("LoadIconW")
)

// page builds a TASKDIALOGCONFIG. Its fields are packed without gaps, so it is
// written byte by byte.
func (d *Dialog) page(page Page, busy bool) []byte {
	var keep []any
	text := func(value string) uint64 {
		if value == "" {
			return 0
		}
		pointer, err := windows.UTF16PtrFromString(value)
		if err != nil {
			return 0
		}
		keep = append(keep, pointer)
		return uint64(uintptr(unsafe.Pointer(pointer)))
	}
	var instance windows.Handle
	_ = windows.GetModuleHandleEx(0, nil, &instance)

	var buttons []byte
	button := func(id uint32, label string) {
		buttons = binary.LittleEndian.AppendUint32(buttons, id)
		buttons = binary.LittleEndian.AppendUint64(buttons, text(label))
	}
	if page.Button != "" {
		button(primaryButton, page.Button)
	}
	flags, common := uint32(enableLinks|fitContent), uint32(0)
	const cancel, closeButton = 0x0008, 0x0020
	if busy {
		flags |= showMarquee
		common = cancel // shown, but it does nothing until the work is over
	} else {
		flags |= allowCancel
		common = cancel
		if page.Button == "" && !page.Waits {
			common = closeButton
		}
	}
	icon := uint64(warningIcon)
	if !page.Trouble {
		handle, _, _ := loadIcon.Call(uintptr(instance), 1)
		if handle == 0 {
			handle, _, _ = loadIcon.Call(0, applicationIcon)
		}
		flags |= useIconHandle
		icon = uint64(handle)
	}
	config := binary.LittleEndian.AppendUint32(nil, 160)
	u32 := func(value uint32) { config = binary.LittleEndian.AppendUint32(config, value) }
	u64 := func(value uint64) { config = binary.LittleEndian.AppendUint64(config, value) }
	u64(0) // no parent
	u64(uint64(instance))
	u32(flags)
	u32(common)
	u64(text(d.Words.Text("title")))
	u64(icon)
	u64(text(page.Title))
	u64(text(page.Text))
	u32(uint32(len(buttons) / 12))
	if len(buttons) == 0 {
		u64(0)
	} else {
		keep = append(keep, buttons)
		u64(uint64(uintptr(unsafe.Pointer(&buttons[0]))))
	}
	if page.Careful {
		u32(cancelButton)
	} else {
		u32(0) // the first button is the default
	}
	u32(0) // no radio buttons
	u64(0)
	u32(0)
	u64(0) // no check box
	u64(text(page.More))
	u64(text(d.Words.Text("moreHide")))
	show := "moreShow"
	if page.Trouble {
		show = "details"
	}
	u64(text(d.Words.Text(show)))
	u64(0) // no icon at the foot
	u64(text(page.Note))
	u64(uint64(dialogCallback))
	u64(uint64(uintptr(unsafe.Pointer(d))))
	u32(0)
	d.mu.Lock()
	d.kept = append(d.kept, keep) // a handful of pages in all
	d.mu.Unlock()
	return config
}

var dialogCallback = windows.NewCallback(func(window, notification, wParam, lParam uintptr, d *Dialog) uintptr {
	return d.notified(window, uint32(notification), wParam, lParam)
})

func (d *Dialog) notified(window uintptr, notification uint32, wParam, lParam uintptr) uintptr {
	const done, stay = 0, 1
	d.mu.Lock()
	d.window = window
	busy, shield, closing := d.busy, d.shield, d.closing
	d.mu.Unlock()
	switch notification {
	case notifyCreated, notifyNavigated:
		if busy {
			_, _, _ = sendMessage.Call(window, wmMarquee, 1, 0)
			_, _, _ = sendMessage.Call(window, wmEnableButton, cancelButton, 0)
		}
		if shield {
			_, _, _ = sendMessage.Call(window, wmButtonShield, primaryButton, 1)
		}
		select {
		case d.shown <- struct{}{}:
		default:
		}
	case notifyButton:
		if closing {
			return done
		}
		if !busy {
			select {
			case d.chosen <- wParam == primaryButton:
			default:
			}
		}
		return stay
	case notifyLink:
		link := windows.UTF16PtrToString(*(**uint16)(unsafe.Pointer(&lParam)))
		open, _ := windows.UTF16PtrFromString("open")
		if target, err := windows.UTF16PtrFromString(link); err == nil {
			_ = windows.ShellExecute(0, open, target, nil, nil, windows.SW_SHOWNORMAL)
		}
	}
	return done
}

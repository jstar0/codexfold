package desktop

import (
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/godbus/dbus/v5"
)

// GTK 3 and WebKitGTK are loaded when the window opens, so the program starts
// on a machine without them. Ubuntu 22.04 has the 4.0 series and newer systems
// have 4.1; the functions used here are the same in both.

var webKits = [][2]string{
	{"libwebkit2gtk-4.1.so.0", "libjavascriptcoregtk-4.1.so.0"},
	{"libwebkit2gtk-4.0.so.37", "libjavascriptcoregtk-4.0.so.18"},
}

// gtk holds the C functions by their C names.
var gtk struct {
	gtk_init_check                                              func(argc, argv uintptr) bool
	gtk_window_new                                              func(kind int32) uintptr
	gtk_window_set_title                                        func(window uintptr, title string)
	gtk_window_set_default_size                                 func(window uintptr, width, height int32)
	gtk_window_set_icon_name                                    func(window uintptr, name string)
	gtk_window_present                                          func(window uintptr)
	gtk_window_get_size                                         func(window uintptr, width, height unsafe.Pointer)
	gtk_window_resize                                           func(window uintptr, width, height int32)
	gtk_container_add                                           func(container, child uintptr)
	gtk_widget_set_size_request                                 func(widget uintptr, width, height int32)
	gtk_widget_show_all                                         func(widget uintptr)
	gtk_widget_destroy                                          func(widget uintptr)
	gtk_widget_get_style_context                                func(widget uintptr) uintptr
	gtk_style_context_lookup_color                              func(context uintptr, name string, color unsafe.Pointer) bool
	gtk_main                                                    func()
	gtk_main_quit                                               func()
	gtk_settings_get_default                                    func() uintptr
	gtk_clipboard_get                                           func(selection uintptr) uintptr
	gtk_clipboard_set_text                                      func(clipboard uintptr, text string, length int32)
	gtk_clipboard_store                                         func(clipboard uintptr)
	gtk_file_chooser_native_new                                 func(title string, parent uintptr, action int32, accept, cancel uintptr) uintptr
	gtk_file_chooser_set_current_name                           func(chooser uintptr, name string)
	gtk_file_chooser_set_do_overwrite_confirmation              func(chooser uintptr, on bool)
	gtk_file_chooser_get_filename                               func(chooser uintptr) uintptr
	gtk_native_dialog_run                                       func(dialog uintptr) int32
	gdk_atom_intern                                             func(name string, onlyIfExists bool) uintptr
	g_set_prgname                                               func(name string)
	g_set_application_name                                      func(name string)
	g_idle_add                                                  func(function, data uintptr) uint32
	g_free                                                      func(pointer uintptr)
	g_object_unref                                              func(object uintptr)
	g_object_get                                                func(object uintptr, name string, value unsafe.Pointer, end uintptr)
	g_object_set                                                func(object uintptr, name string, value int64, end uintptr)
	g_signal_connect_data                                       func(object uintptr, signal string, handler, data, destroy uintptr, flags int32) uint64
	webkit_web_context_new_ephemeral                            func() uintptr
	webkit_web_view_new_with_context                            func(context uintptr) uintptr
	webkit_web_view_get_user_content_manager                    func(view uintptr) uintptr
	webkit_web_view_get_settings                                func(view uintptr) uintptr
	webkit_web_view_load_html                                   func(view uintptr, html string, base uintptr)
	webkit_web_view_run_javascript                              func(view uintptr, script string, cancel, done, data uintptr)
	webkit_web_view_set_background_color                        func(view uintptr, color unsafe.Pointer)
	webkit_web_view_set_zoom_level                              func(view uintptr, zoom float64)
	webkit_settings_set_hardware_acceleration_policy            func(settings uintptr, policy int32)
	webkit_user_content_manager_register_script_message_handler func(manager uintptr, name string) bool
	webkit_javascript_result_get_js_value                       func(result uintptr) uintptr
	webkit_policy_decision_ignore                               func(decision uintptr)
	pango_font_description_from_string                          func(text string) uintptr
	pango_font_description_get_family                           func(font uintptr) uintptr
	pango_font_description_free                                 func(font uintptr)
	jsc_value_to_string                                         func(value uintptr) uintptr
}

type rgba struct{ red, green, blue, alpha float64 }

func (c rgba) css() string {
	part := func(v float64) int { return int(math.Round(v * 255)) }
	return fmt.Sprintf("rgb(%d %d %d / %.3f)", part(c.red), part(c.green), part(c.blue), c.alpha)
}

type linuxHost struct {
	mu     sync.Mutex
	queue  []func()
	idle   uintptr
	window uintptr
	view   uintptr
	loaded bool
	dark   bool    // what the desktop prefers
	scale  float64 // of the person's text
	height float64
}

func newHost() (host, int) {
	// Drawing one small page needs no graphics card, and some drivers show an
	// empty window when WebKitGTK uses one.
	_ = os.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "1")
	if err := loadGTK(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		return nil, windowNoWebKit
	}
	h := &linuxHost{}
	h.idle = purego.NewCallback(func(uintptr) uintptr {
		h.mu.Lock()
		queue := h.queue
		h.queue = nil
		h.mu.Unlock()
		for _, one := range queue {
			one()
		}
		return 0
	})
	go h.followColors()
	return h, 0
}

// followColors asks whether the desktop is dark while the window still loads,
// and listens for a change.
func (h *linuxHost) followColors() {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer bus.Close()
	signals := make(chan *dbus.Signal, 8)
	bus.Signal(signals)
	_ = bus.AddMatchSignal(dbus.WithMatchInterface(settingsName), dbus.WithMatchMember("SettingChanged"), dbus.WithMatchArg(0, appearance))
	for more := true; more; _, more = <-signals {
		if dark, known := prefersDark(bus); known {
			h.post(func() { h.dark = dark; h.look() })
		}
	}
}

func loadGTK() error {
	var libraries []uintptr
	open := func(names ...string) error {
		for _, name := range names {
			library, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err != nil {
				return err
			}
			libraries = append(libraries, library)
		}
		return nil
	}
	err := errors.New("no WebKitGTK")
	for _, pair := range webKits {
		if err = open(pair[:]...); err == nil {
			break
		}
	}
	if err == nil {
		err = open("libgtk-3.so.0", "libgdk-3.so.0", "libgobject-2.0.so.0", "libglib-2.0.so.0", "libpango-1.0.so.0")
	}
	if err != nil {
		return err
	}
	functions := reflect.ValueOf(&gtk).Elem()
	for index := range functions.NumField() {
		name, found := functions.Type().Field(index).Name, false
		for _, library := range libraries {
			if address, err := purego.Dlsym(library, name); err == nil {
				// The fields are not exported, so go through their address.
				field := functions.Field(index)
				purego.RegisterFunc(reflect.NewAt(field.Type(), field.Addr().UnsafePointer()).Interface(), address)
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("the system's GTK has no %s", name)
		}
	}
	return nil
}

func (h *linuxHost) post(what func()) {
	h.mu.Lock()
	h.queue = append(h.queue, what)
	h.mu.Unlock()
	gtk.g_idle_add(h.idle, 0)
}

func (h *linuxHost) connect(object uintptr, signal string, handler any) {
	gtk.g_signal_connect_data(object, signal, purego.NewCallback(handler), 0, 0, 0)
}

func (h *linuxHost) run(document string, height float64, received func(string)) error {
	h.height = height
	// The name ties the window to codexfold.desktop, which has the icon.
	gtk.g_set_prgname("codexfold")
	gtk.g_set_application_name("CodexFold")
	if !gtk.gtk_init_check(0, 0) {
		return errors.New("no desktop to open a window on")
	}
	h.window = gtk.gtk_window_new(0)
	gtk.gtk_window_set_title(h.window, "CodexFold")
	gtk.gtk_window_set_icon_name(h.window, "codexfold")

	// Ephemeral: the page leaves nothing on the disk.
	h.view = gtk.webkit_web_view_new_with_context(gtk.webkit_web_context_new_ephemeral())
	const neverAccelerate = 2
	gtk.webkit_settings_set_hardware_acceleration_policy(gtk.webkit_web_view_get_settings(h.view), neverAccelerate)
	manager := gtk.webkit_web_view_get_user_content_manager(h.view)
	h.connect(manager, "script-message-received::codexfold", func(_, result, _ uintptr) uintptr {
		text := gtk.jsc_value_to_string(gtk.webkit_javascript_result_get_js_value(result))
		received(goString(text))
		gtk.g_free(text)
		return 0
	})
	gtk.webkit_user_content_manager_register_script_message_handler(manager, "codexfold")
	h.connect(h.view, "load-changed", func(_ uintptr, event uintptr, _ uintptr) uintptr {
		const finished = 3
		if uint32(event) == finished && !h.loaded {
			h.loaded = true
			h.look()
			gtk.gtk_widget_show_all(h.window)
			gtk.gtk_window_present(h.window)
		}
		return 0
	})
	// Nothing can lead away from the page, such as a file dropped on it.
	h.connect(h.view, "decide-policy", func(_, decision, _, _ uintptr) uintptr {
		if !h.loaded {
			return 0
		}
		gtk.webkit_policy_decision_ignore(decision)
		return 1
	})
	h.connect(h.view, "context-menu", func(_, _, _, _, _ uintptr) uintptr { return 1 })
	h.connect(h.window, "destroy", func(_, _ uintptr) uintptr {
		h.window = 0
		gtk.gtk_main_quit()
		return 0
	})
	gtk.gtk_container_add(h.window, h.view)

	changed := func(_, _, _ uintptr) uintptr { h.look(); return 0 }
	settings := gtk.gtk_settings_get_default()
	for _, name := range []string{"gtk-theme-name", "gtk-font-name"} {
		h.connect(settings, "notify::"+name, changed)
	}
	h.look()
	gtk.webkit_web_view_load_html(h.view, document, 0)
	gtk.gtk_main()
	return nil
}

// look takes the colors of the desktop's own theme over into the page.
func (h *linuxHost) look() {
	if h.window == 0 {
		return
	}
	settings := gtk.gtk_settings_get_default()
	var themeName uintptr
	gtk.g_object_get(settings, "gtk-theme-name", unsafe.Pointer(&themeName), 0)
	dark := strings.HasSuffix(strings.ToLower(goString(themeName)), "-dark")
	gtk.g_free(themeName)
	dark = dark || h.dark
	want, have := int64(0), int32(0)
	if dark {
		want = 1
	}
	gtk.g_object_get(settings, "gtk-application-prefer-dark-theme", unsafe.Pointer(&have), 0)
	if int64(have) != want {
		gtk.g_object_set(settings, "gtk-application-prefer-dark-theme", want, 0) // the title bar follows
	}

	// WebKit makes the page as large as the person's text. The window has to
	// grow with it: large text raises the DPI, which is 96 at the normal size.
	if dpi := int32(0); !h.loaded {
		gtk.g_object_get(settings, "gtk-xft-dpi", unsafe.Pointer(&dpi), 0)
		h.scale = min(max(float64(dpi)/1024/96, 1), 3)
		gtk.gtk_window_set_default_size(h.window, int32(windowWidth*h.scale), int32(h.height*h.scale))
		gtk.gtk_widget_set_size_request(h.view, windowMinWidth, windowMinHeight)
	}

	style, colors := gtk.gtk_widget_get_style_context(h.window), map[string]string{}
	for name, from := range map[string]string{"bg": "theme_bg_color", "card": "theme_base_color", "text": "theme_fg_color", "accent": "theme_selected_bg_color"} {
		var color rgba
		if gtk.gtk_style_context_lookup_color(style, from, unsafe.Pointer(&color)) {
			colors[name] = color.css()
			if name == "bg" {
				gtk.webkit_web_view_set_background_color(h.view, unsafe.Pointer(&color))
			}
		}
	}
	var fontName uintptr
	gtk.g_object_get(settings, "gtk-font-name", unsafe.Pointer(&fontName), 0)
	font := gtk.pango_font_description_from_string(goString(fontName))
	if family := goString(gtk.pango_font_description_get_family(font)); family != "" {
		colors["font"] = `"` + strings.NewReplacer(`"`, "", `\`, "").Replace(family) + `"`
	}
	gtk.pango_font_description_free(font)
	gtk.g_free(fontName)
	h.evaluate(pageCall(toWindow{Theme: &theme{System: "linux", Dark: dark, Colors: colors}}))
}

func (h *linuxHost) evaluate(script string) {
	// The page may ask before WebKit calls it loaded, so do not wait for that.
	if h.view != 0 && h.window != 0 {
		gtk.webkit_web_view_run_javascript(h.view, script, 0, 0, 0)
	}
}

func (h *linuxHost) raise() {
	if h.window != 0 {
		gtk.gtk_window_present(h.window)
	}
}

func (h *linuxHost) close() {
	if h.window != 0 {
		gtk.gtk_widget_destroy(h.window)
	}
}

func (h *linuxHost) resize(height float64) {
	if h.window == 0 {
		return
	}
	var width, before int32
	gtk.gtk_window_get_size(h.window, unsafe.Pointer(&width), unsafe.Pointer(&before))
	wanted := int32(math.Ceil(height * h.scale))
	gtk.gtk_widget_set_size_request(h.view, windowMinWidth, min(windowMinHeight, wanted))
	gtk.gtk_window_resize(h.window, width, wanted)
}

func (h *linuxHost) copy(text string) {
	clipboard := gtk.gtk_clipboard_get(gtk.gdk_atom_intern("CLIPBOARD", false))
	gtk.gtk_clipboard_set_text(clipboard, text, -1)
	gtk.gtk_clipboard_store(clipboard)
}

func (h *linuxHost) savePath(title, name string) string {
	const save, accepted = 1, -3
	dialog := gtk.gtk_file_chooser_native_new(title, h.window, save, 0, 0)
	defer gtk.g_object_unref(dialog)
	gtk.gtk_file_chooser_set_do_overwrite_confirmation(dialog, true)
	gtk.gtk_file_chooser_set_current_name(dialog, name)
	if gtk.gtk_native_dialog_run(dialog) != accepted {
		return ""
	}
	path := gtk.gtk_file_chooser_get_filename(dialog)
	defer gtk.g_free(path)
	return goString(path)
}

// goString copies a C string.
func goString(address uintptr) string {
	if address == 0 {
		return ""
	}
	start := *(*unsafe.Pointer)(unsafe.Pointer(&address))
	length := 0
	for *(*byte)(unsafe.Add(start, length)) != 0 {
		length++
	}
	return string(unsafe.Slice((*byte)(start), length))
}

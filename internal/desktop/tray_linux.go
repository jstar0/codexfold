package desktop

import (
	"context"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/introspect"
	"github.com/godbus/dbus/v5/prop"
)

// The icon is a StatusNotifierItem and its menu a com.canonical.dbusmenu, the
// two D-Bus interfaces that KDE, Ubuntu's GNOME and most other panels read.

const (
	itemPath  = dbus.ObjectPath("/StatusNotifierItem")
	menuPath  = dbus.ObjectPath("/StatusNotifierItem/Menu")
	itemName  = "org.kde.StatusNotifierItem"
	menuName  = "com.canonical.dbusmenu"
	watchName = "org.kde.StatusNotifierWatcher"
	notesName = "org.freedesktop.Notifications"
)

type linuxTray struct {
	bus     *dbus.Conn
	name    string
	do      func(string)
	stopped chan struct{}
	item    *prop.Properties
	review  string

	mu       sync.Mutex
	state    trayState
	dark     bool // the panel is dark
	revision uint32
	note     uint32
}

type pixmap struct {
	Width, Height int32
	Data          []byte
}

type tip struct {
	Icon  string
	Image []pixmap
	Title string
	Text  string
}

func newTray(language Language, do func(string)) (trayIcon, error) {
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("no desktop session: %w", err)
	}
	t := &linuxTray{
		bus: bus, name: fmt.Sprintf("%s-%d-1", itemName, os.Getpid()), do: do,
		stopped: make(chan struct{}), review: language.text("panelReview"), dark: true,
	}
	t.state = trayState{Health: Unknown, Tooltip: "CodexFold"}
	value := func(v any) *prop.Prop { return &prop.Prop{Value: v, Emit: prop.EmitFalse} }
	t.item, err = prop.Export(bus, itemPath, prop.Map{itemName: {
		"Category": value("SystemServices"), "Id": value("codexfold"), "Title": value("CodexFold"), "Status": value("Active"),
		"WindowId": value(int32(0)), "IconThemePath": value(""), "IconName": value(""), "IconPixmap": value(t.icon()),
		"OverlayIconName": value(""), "OverlayIconPixmap": value([]pixmap{}), "AttentionIconName": value(""), "AttentionIconPixmap": value([]pixmap{}), "AttentionMovieName": value(""),
		"IconAccessibleDesc": value("CodexFold"), "AttentionAccessibleDesc": value(""),
		"ToolTip": value(tip{Title: "CodexFold", Image: []pixmap{}}), "ItemIsMenu": value(false), "Menu": value(menuPath),
	}})
	if err != nil {
		return nil, err
	}
	menu, err := prop.Export(bus, menuPath, prop.Map{menuName: {
		"Version": value(uint32(3)), "TextDirection": value("ltr"), "Status": value("normal"), "IconThemePath": value([]string{}),
	}})
	if err != nil {
		return nil, err
	}
	for _, one := range []struct {
		object     any
		path       dbus.ObjectPath
		name       string
		properties *prop.Properties
	}{{trayItem{t}, itemPath, itemName, t.item}, {trayMenu{t}, menuPath, menuName, menu}} {
		if err := bus.Export(one.object, one.path, one.name); err != nil {
			return nil, err
		}
		node := &introspect.Node{Name: string(one.path), Interfaces: []introspect.Interface{
			introspect.IntrospectData, prop.IntrospectData,
			{Name: one.name, Methods: introspect.Methods(one.object), Properties: one.properties.Introspection(one.name)},
		}}
		if err := bus.Export(introspect.NewIntrospectable(node), one.path, "org.freedesktop.DBus.Introspectable"); err != nil {
			return nil, err
		}
	}
	if _, err := bus.RequestName(t.name, dbus.NameFlagDoNotQueue); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *linuxTray) stop() { close(t.stopped) }

func (t *linuxTray) run() {
	defer t.bus.Close()
	signals := make(chan *dbus.Signal, 16)
	t.bus.Signal(signals)
	for _, match := range [][]dbus.MatchOption{
		{dbus.WithMatchInterface("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, watchName)},
		{dbus.WithMatchInterface(notesName), dbus.WithMatchMember("ActionInvoked")},
		{dbus.WithMatchInterface(settingsName), dbus.WithMatchMember("SettingChanged"), dbus.WithMatchArg(0, appearance)},
		{dbus.WithMatchInterface(kdeChange), dbus.WithMatchMember("ConfigChanged"), dbus.WithMatchObjectPath("/plasmarc")},
	} {
		_ = t.bus.AddMatchSignal(match...)
	}
	t.register()
	go t.color()
	for {
		select {
		case <-t.stopped:
			return
		case signal, ok := <-signals:
			if !ok {
				return
			}
			switch signal.Name {
			case "org.freedesktop.DBus.NameOwnerChanged":
				if owner, _ := signal.Body[2].(string); owner != "" {
					t.register() // the panel started, or started again
				}
			case notesName + ".ActionInvoked":
				t.mu.Lock()
				ours := t.note != 0 && signal.Body[0] == t.note
				t.mu.Unlock()
				if ours {
					go t.do("open")
				}
			case settingsName + ".SettingChanged", kdeChange + ".ConfigChanged":
				go t.color()
			}
		}
	}
}

// register puts the icon in the panel. Without a panel that takes icons the
// window still opens from the app list.
func (t *linuxTray) register() {
	t.bus.Object(watchName, "/StatusNotifierWatcher").Go(watchName+".RegisterStatusNotifierItem", dbus.FlagNoAutoStart, nil, t.name)
}

// visible is whether there is a panel that takes icons.
func (t *linuxTray) visible() bool {
	var has bool
	err := t.bus.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, watchName).Store(&has)
	return err == nil && has
}

func (t *linuxTray) show(state trayState) {
	t.mu.Lock()
	icon := t.state.Health != state.Health
	menu := !slices.Equal(t.state.Items, state.Items)
	t.state = state
	if menu {
		t.revision++
	}
	revision := t.revision
	t.item.SetMust(itemName, "IconPixmap", t.icon())
	t.item.SetMust(itemName, "IconAccessibleDesc", "CodexFold: "+state.Tooltip)
	t.item.SetMust(itemName, "ToolTip", tip{Title: "CodexFold", Text: state.Tooltip, Image: []pixmap{}})
	t.mu.Unlock()
	if icon {
		_ = t.bus.Emit(itemPath, itemName+".NewIcon")
	}
	_ = t.bus.Emit(itemPath, itemName+".NewToolTip")
	if menu {
		_ = t.bus.Emit(menuPath, menuName+".LayoutUpdated", revision, int32(0))
	}
}

func (t *linuxTray) notify(title, text string) {
	t.mu.Lock()
	replaces := t.note
	t.mu.Unlock()
	notes := t.bus.Object(notesName, "/org/freedesktop/Notifications")
	if title == "" {
		_ = notes.Call(notesName+".CloseNotification", 0, replaces).Err // it may be gone already
		return
	}
	hints := map[string]dbus.Variant{"desktop-entry": dbus.MakeVariant("codexfold")}
	var id uint32
	call := notes.Call(notesName+".Notify", 0,
		"CodexFold", replaces, "codexfold", title, text, []string{"default", t.review}, hints, int32(-1))
	if call.Store(&id) == nil {
		t.mu.Lock()
		t.note = id
		t.mu.Unlock()
	}
}

const (
	settingsName = "org.freedesktop.portal.Settings"
	appearance   = "org.freedesktop.appearance"
	kdeChange    = "org.kde.kconfig.notify"
)

// prefersDark asks the desktop, which may take seconds when it has to start
// the service that answers. known is false when it does not say.
func prefersDark(bus *dbus.Conn) (dark, known bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var value dbus.Variant
	err := bus.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
		CallWithContext(ctx, settingsName+".Read", 0, appearance, "color-scheme").Store(&value)
	if err != nil {
		return false, false
	}
	for {
		inner, nested := value.Value().(dbus.Variant)
		if !nested {
			break
		}
		value = inner
	}
	scheme, ok := value.Value().(uint32)
	return scheme == 1, ok
}

// color decides the color of the icon. Most panels are dark whatever the
// windows look like; LXQt's follows them. KDE's does too, unless its style has
// its own colors: on Fedora the windows are light and the panel is dark.
func (t *linuxTray) color() {
	desktop := strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP"))
	if !strings.Contains(desktop, "KDE") && !strings.Contains(desktop, "LXQT") {
		return
	}
	dark, known := false, false
	if strings.Contains(desktop, "KDE") {
		dark, known = plasmaPanelDark()
	}
	if !known {
		dark, _ = prefersDark(t.bus)
	}
	t.mu.Lock()
	t.dark = dark
	t.item.SetMust(itemName, "IconPixmap", t.icon())
	t.mu.Unlock()
	_ = t.bus.Emit(itemPath, itemName+".NewIcon")
}

// plasmaPanelDark reads which style the panel of KDE has and the colors that
// belong to it. known is false when the style takes the colors of the windows.
func plasmaPanelDark() (dark, known bool) {
	home := folderOf("XDG_CONFIG_HOME", ".config")
	settings := append([]string{home, filepath.Join(home, "kdedefaults")}, foldersOf("XDG_CONFIG_DIRS", "/etc/xdg")...)
	style := firstSetting(settings, "plasmarc", "Theme", "name")
	if style == "" {
		style = "default"
	}
	styles := append([]string{folderOf("XDG_DATA_HOME", ".local/share")}, foldersOf("XDG_DATA_DIRS", "/usr/local/share:/usr/share")...)
	background := firstSetting(styles, filepath.Join("plasma", "desktoptheme", filepath.Base(style), "colors"), "Colors:Window", "BackgroundNormal")
	var red, green, blue int
	if _, err := fmt.Sscanf(background, "%d,%d,%d", &red, &green, &blue); err != nil {
		return false, false
	}
	return 299*red+587*green+114*blue < 128*1000, true
}

func foldersOf(variable, otherwise string) []string {
	if value := os.Getenv(variable); value != "" {
		otherwise = value
	}
	return filepath.SplitList(otherwise)
}

// firstSetting finds a value in the first of the folders whose file has it.
func firstSetting(folders []string, file, group, key string) string {
	for _, folder := range folders {
		data, err := os.ReadFile(filepath.Join(folder, file))
		if err != nil {
			continue
		}
		inGroup := false
		for line := range strings.Lines(string(data)) {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") {
				inGroup = line == "["+group+"]"
			} else if name, value, found := strings.Cut(line, "="); inGroup && found && strings.TrimSpace(name) == key {
				return strings.TrimSpace(value)
			}
		}
	}
	return ""
}

func (t *linuxTray) icon() []pixmap {
	tint := ink
	if t.dark {
		tint = white
	}
	var icons []pixmap
	for _, size := range []int{16, 22, 24, 32, 44, 48} {
		icons = append(icons, pixmap{int32(size), int32(size), argb(trayMark(size, tint, t.state.Health))})
	}
	return icons
}

func argb(picture *image.NRGBA) []byte {
	data := make([]byte, len(picture.Pix))
	for index := 0; index < len(data); index += 4 {
		data[index], data[index+1], data[index+2], data[index+3] = picture.Pix[index+3], picture.Pix[index], picture.Pix[index+1], picture.Pix[index+2]
	}
	return data
}

// trayItem is what a panel calls on the icon.
type trayItem struct{ tray *linuxTray }

func (i trayItem) Activate(_, _ int32) *dbus.Error {
	go i.tray.do("open")
	return nil
}
func (i trayItem) SecondaryActivate(_, _ int32) *dbus.Error { return nil }
func (i trayItem) ContextMenu(_, _ int32) *dbus.Error       { return nil }
func (i trayItem) Scroll(_ int32, _ string) *dbus.Error     { return nil }

// trayMenu is what a panel calls on the menu. Item 0 is the menu itself and
// the lines follow it from 1.
type trayMenu struct{ tray *linuxTray }

type menuNode struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

type menuProperties struct {
	ID         int32
	Properties map[string]dbus.Variant
}

type menuEvent struct {
	ID   int32
	Name string
	Data dbus.Variant
	Time uint32
}

func (item menuItem) properties() map[string]dbus.Variant {
	if item.Separator {
		return map[string]dbus.Variant{"type": dbus.MakeVariant("separator")}
	}
	properties := map[string]dbus.Variant{
		"label": dbus.MakeVariant(strings.ReplaceAll(item.Text, "_", "__")), "enabled": dbus.MakeVariant(item.Action != ""), "visible": dbus.MakeVariant(true),
	}
	if item.Checkable {
		state := int32(0)
		if item.Checked {
			state = 1
		}
		properties["toggle-type"], properties["toggle-state"] = dbus.MakeVariant("checkmark"), dbus.MakeVariant(state)
	}
	return properties
}

func (m trayMenu) items() ([]menuItem, uint32) {
	m.tray.mu.Lock()
	defer m.tray.mu.Unlock()
	return m.tray.state.Items, m.tray.revision
}

func (m trayMenu) GetLayout(parent, depth int32, _ []string) (uint32, menuNode, *dbus.Error) {
	items, revision := m.items()
	if parent != 0 {
		node := menuNode{ID: parent, Properties: map[string]dbus.Variant{}, Children: []dbus.Variant{}}
		if int(parent) <= len(items) {
			node.Properties = items[parent-1].properties()
		}
		return revision, node, nil
	}
	root := menuNode{Properties: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: []dbus.Variant{}}
	for index, item := range items {
		if depth != 0 {
			root.Children = append(root.Children, dbus.MakeVariant(menuNode{int32(index + 1), item.properties(), []dbus.Variant{}}))
		}
	}
	return revision, root, nil
}

func (m trayMenu) GetGroupProperties(ids []int32, _ []string) ([]menuProperties, *dbus.Error) {
	items, _ := m.items()
	found := []menuProperties{}
	for index, item := range items {
		if len(ids) == 0 || slices.Contains(ids, int32(index+1)) {
			found = append(found, menuProperties{int32(index + 1), item.properties()})
		}
	}
	return found, nil
}

func (m trayMenu) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	items, _ := m.items()
	if id >= 1 && int(id) <= len(items) {
		if value, ok := items[id-1].properties()[name]; ok {
			return value, nil
		}
	}
	return dbus.MakeVariant(""), nil
}

func (m trayMenu) Event(id int32, name string, _ dbus.Variant, _ uint32) *dbus.Error {
	items, _ := m.items()
	if name == "clicked" && id >= 1 && int(id) <= len(items) && items[id-1].Action != "" {
		go m.tray.do(items[id-1].Action)
	}
	return nil
}

func (m trayMenu) EventGroup(events []menuEvent) ([]int32, *dbus.Error) {
	for _, one := range events {
		_ = m.Event(one.ID, one.Name, one.Data, one.Time)
	}
	return []int32{}, nil
}

func (m trayMenu) AboutToShow(int32) (bool, *dbus.Error) { return false, nil }

func (m trayMenu) AboutToShowGroup([]int32) ([]int32, []int32, *dbus.Error) {
	return []int32{}, []int32{}, nil
}

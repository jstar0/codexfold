package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Windows only lets administrators register a mount, unless WinFsp is set to do
// it for everybody. The setting belongs to the whole computer. CodexFold turns
// it on when it is off, writes down what was there, and puts that back when it
// is turned off itself. One that was on already is not CodexFold's to change.
const (
	winFspKey       = `SOFTWARE\WOW6432Node\WinFsp`
	winFspSetting   = "MountUseMountmgrFromFSD"
	winFspRecordKey = `SOFTWARE\CodexFold`
	winFspRecord    = "WinFsp " + winFspSetting + " before"
	winFspWasAbsent = "absent"
	winFspAllowed   = 1
	winFspCommand   = "fs service winfsp-setting "
)

// winFspRegistry is where the setting and the record are; tests use another one.
type winFspRegistry struct {
	root            registry.Key
	setting, record string
}

var systemWinFsp = winFspRegistry{registry.LOCAL_MACHINE, winFspKey, winFspRecordKey}

// value returns the setting, and false when there is none.
func (r winFspRegistry) value() (uint64, bool, error) {
	key, err := registry.OpenKey(r.root, r.setting, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, false, errors.New("CodexFold needs WinFsp 2.1 or newer to mount its folder; install it from https://winfsp.dev/rel/")
	}
	if err != nil {
		return 0, false, fmt.Errorf("look for WinFsp: %w", err)
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue(winFspSetting)
	if errors.Is(err, registry.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read the setting %s of WinFsp: %w", winFspSetting, err)
	}
	return value, true, nil
}

// before returns what the setting was before CodexFold changed it, or "" when
// CodexFold did not.
func (r winFspRegistry) before() (string, error) {
	key, err := registry.OpenKey(r.root, r.record, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer key.Close()
	before, _, err := key.GetStringValue(winFspRecord)
	if errors.Is(err, registry.ErrNotExist) {
		return "", nil
	}
	return before, err
}

// MissingDriver names the driver that has to be installed first, or nothing.
func MissingDriver() string {
	if systemWinFsp.missing() {
		return "WinFsp"
	}
	return ""
}

// missing looks for the folder that WinFsp is loaded from. Its key alone says
// nothing: the setting that CodexFold made there outlives a removal of WinFsp.
func (r winFspRegistry) missing() bool {
	key, err := registry.OpenKey(r.root, r.setting, registry.QUERY_VALUE)
	if err != nil {
		return errors.Is(err, registry.ErrNotExist)
	}
	defer key.Close()
	folder, _, err := key.GetStringValue("InstallDir")
	if err != nil {
		return errors.Is(err, registry.ErrNotExist)
	}
	_, err = os.Stat(filepath.Join(folder, "bin"))
	return errors.Is(err, os.ErrNotExist)
}

// allow turns the setting on. It writes the record first, so that a crash in
// between cannot leave a change that nobody knows of.
func (r winFspRegistry) allow() error {
	value, present, err := r.value()
	if err != nil || present && value == winFspAllowed {
		return err
	}
	before := winFspWasAbsent
	if present {
		before = strconv.FormatUint(value, 10)
	}
	record, _, err := registry.CreateKey(r.root, r.record, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer record.Close()
	if err := record.SetStringValue(winFspRecord, before); err != nil {
		return err
	}
	key, err := registry.OpenKey(r.root, r.setting, registry.SET_VALUE)
	if err == nil {
		err = errors.Join(key.SetDWordValue(winFspSetting, winFspAllowed), key.Close())
	}
	if err != nil {
		return errors.Join(err, r.restore())
	}
	return nil
}

// restore undoes allow. A setting that somebody changed since then stays.
func (r winFspRegistry) restore() error {
	before, err := r.before()
	if err != nil || before == "" {
		return err
	}
	// Without WinFsp there is no setting either, only the record of it.
	if value, present, err := r.value(); err == nil && present && value == winFspAllowed {
		key, err := registry.OpenKey(r.root, r.setting, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer key.Close()
		if before == winFspWasAbsent {
			err = key.DeleteValue(winFspSetting)
		} else {
			var old uint64
			if old, err = strconv.ParseUint(before, 10, 32); err == nil {
				err = key.SetDWordValue(winFspSetting, uint32(old))
			}
		}
		if err != nil {
			return fmt.Errorf("put the setting %s of WinFsp back to %s: %w", winFspSetting, before, err)
		}
	}
	record, err := registry.OpenKey(r.root, r.record, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer record.Close()
	if err := record.DeleteValue(winFspRecord); err != nil {
		return err
	}
	if info, err := record.Stat(); err != nil || info.ValueCount != 0 || info.SubKeyCount != 0 {
		return err
	}
	return registry.DeleteKey(r.root, r.record)
}

// ChangeWinFspSetting is what the administrator's part of AllowMounts and
// RestoreMountSetting runs. The setting is for the whole computer, so it is only
// put back when nobody but person, a security identifier, still needs it.
func ChangeWinFspSetting(allow bool, person string) error {
	if allow {
		return systemWinFsp.allow()
	}
	if others, err := OthersUseCodexFold(person); err != nil || others {
		return err
	}
	return systemWinFsp.restore()
}

// AllowMounts makes sure that WinFsp is there and may register a mount. It says
// on out what it is about to change and why before Windows asks for permission,
// and returns whether it changed anything.
func AllowMounts(out io.Writer) (bool, error) {
	value, present, err := systemWinFsp.value()
	if err != nil || present && value == winFspAllowed {
		return false, err
	}
	fmt.Fprintf(out, "CodexFold changes one setting of WinFsp, %s. It lets WinFsp register a mount with Windows for people who are not administrators; without it Codex cannot resume folded sessions. "+
		"It applies to every program that uses WinFsp. Turning CodexFold off puts it back. Windows asks for permission now.\n", winFspSetting)
	if err := asAdministrator("allow"); err != nil {
		return false, err
	}
	if value, present, err = systemWinFsp.value(); err == nil && (!present || value != winFspAllowed) {
		err = errors.New("the setting of WinFsp was not changed")
	}
	return err == nil, err
}

// RestoreMountSetting puts the setting back if CodexFold changed it.
func RestoreMountSetting(out io.Writer) error {
	before, err := systemWinFsp.before()
	if err != nil || before == "" {
		return err
	}
	fmt.Fprintf(out, "CodexFold puts the setting %s of WinFsp back as it was before. Windows asks for permission now.\n", winFspSetting)
	if err := asAdministrator("restore"); err != nil {
		return err
	}
	if before, err = systemWinFsp.before(); err == nil && before != "" {
		fmt.Fprintf(out, "The setting stays on, because somebody else uses CodexFold on this computer. It is put back when they turn it off.\n")
	}
	return err
}

// asAdministrator runs the hidden command winfsp-setting with administrator
// rights and waits until it is done.
func asAdministrator(action string) error {
	// An administrator who gives permission for somebody else is another person.
	person, err := currentSID()
	if err != nil {
		return err
	}
	if windows.GetCurrentProcessToken().IsElevated() {
		return ChangeWinFspSetting(action == "allow", person)
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	arguments := winFspCommand + action + " " + person
	code, err := RunAsAdministrator(program, arguments)
	if err == nil && code != 0 {
		err = fmt.Errorf("the part with administrator rights ended with %d", code)
	}
	if err != nil {
		return fmt.Errorf("the setting of WinFsp was not changed: %w; in a terminal opened as administrator, run: & \"%s\" %s", err, program, arguments)
	}
	return nil
}

// MountsAllowed reports whether WinFsp is there and may register mounts.
func MountsAllowed() bool {
	value, present, err := systemWinFsp.value()
	return err == nil && present && value == winFspAllowed
}

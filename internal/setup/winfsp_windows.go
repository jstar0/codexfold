package setup

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"github.com/jstar0/codexfold/internal/service"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// WinFsp is the driver behind the mount. The setup brings the unmodified
// installer of the WinFsp project. A WinFsp that is there already stays as it
// is; one the setup installed is removed with CodexFold, which a record in the
// registry tells apart.
const (
	recordKey     = `SOFTWARE\CodexFold`
	winFspRecord  = "WinFsp installed"
	winFspPackage = "winfsp.msi"
	oldestWinFsp  = "2.1"

	// AdministratorFlag starts the part that needs administrator rights.
	AdministratorFlag  = "--administrator"
	administratorAllow = "allow"
	administratorUndo  = "undo"

	restartNeeded = 3010 // ERROR_SUCCESS_REBOOT_REQUIRED
)

type winFsp struct{ product, version string }

// installedWinFsp returns an empty product when WinFsp is not installed.
func installedWinFsp() (winFsp, error) {
	const list = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`
	for _, view := range []uint32{registry.WOW64_64KEY, registry.WOW64_32KEY} {
		key, err := registry.OpenKey(registry.LOCAL_MACHINE, list, registry.ENUMERATE_SUB_KEYS|view)
		if err != nil {
			return winFsp{}, err
		}
		names, err := key.ReadSubKeyNames(-1)
		_ = key.Close()
		if err != nil {
			return winFsp{}, err
		}
		for _, name := range names {
			if !strings.HasPrefix(name, "{") {
				continue
			}
			product, err := registry.OpenKey(registry.LOCAL_MACHINE, list+`\`+name, registry.QUERY_VALUE|view)
			if err != nil {
				continue
			}
			title, _, _ := product.GetStringValue("DisplayName")
			version, _, _ := product.GetStringValue("DisplayVersion")
			_ = product.Close()
			if title == "WinFsp" || strings.HasPrefix(title, "WinFsp 20") {
				return winFsp{name, version}, nil
			}
		}
	}
	return winFsp{}, nil
}

func older(version, than string) bool {
	a, b := strings.Split(version, "."), strings.Split(than, ".")
	for i := range b {
		if i >= len(a) {
			return true
		}
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return false
}

// NeedsAdministrator reports whether Install will ask for administrator rights.
func NeedsAdministrator() bool {
	found, err := installedWinFsp()
	return err != nil || found.product == "" || !service.MountsAllowed()
}

// allowWinFsp installs WinFsp if it is missing and lets it register mounts.
// Windows asks for permission once for both.
func (s *Setup) allowWinFsp() error {
	found, err := installedWinFsp()
	if err != nil {
		return err
	}
	if found.product != "" && older(found.version, oldestWinFsp) {
		return Problem{s.Words.Text("oldWinFsp", found.version, oldestWinFsp)}
	}
	if found.product != "" && service.MountsAllowed() {
		return nil
	}
	if err := s.asAdministrator(administratorAllow); errors.Is(err, errRestart) {
		return Problem{s.Words.Text("restart")}
	} else if err != nil {
		return err
	}
	if !service.MountsAllowed() {
		return errors.New("WinFsp was installed but does not allow mounts")
	}
	return nil
}

// restoreWinFsp undoes allowWinFsp.
func (s *Setup) restoreWinFsp() error {
	if !recorded() {
		return nil
	}
	for {
		err := s.asAdministrator(administratorUndo)
		if errors.Is(err, errRestart) {
			return nil // Windows deletes the rest of the driver when it restarts.
		}
		if !errors.Is(err, ErrStopped) {
			return err
		}
		if !s.UI.Ask(Page{Title: s.Words.Text("permissionTitle"), Text: s.Words.Text("permissionText"), Button: s.Words.Text("again"), Shield: true}) {
			return Problem{s.Words.Text("winFspStays")}
		}
	}
}

// recorded reports whether anything of WinFsp has to be undone.
func recorded() bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, recordKey, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	return key.Close() == nil
}

// asAdministrator runs this program again with administrator rights. An
// administrator who gives permission may be somebody else, so it is told for
// whom it works.
func (s *Setup) asAdministrator(action string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	person := user.User.Sid.String()
	if windows.GetCurrentProcessToken().IsElevated() {
		return exitError(Administrator(action, person, s.Payload))
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	code, err := service.RunAsAdministrator(program, AdministratorFlag+" "+action+" "+person)
	if errors.Is(err, windows.ERROR_CANCELLED) {
		return ErrStopped
	}
	if err != nil {
		return err
	}
	return exitError(int(code))
}

func exitError(code int) error {
	switch code {
	case 0:
		return nil
	case restartNeeded:
		return errRestart
	}
	return fmt.Errorf("the part that needs administrator rights failed: %w", syscall.Errno(code))
}

var errRestart = errors.New("Windows has to be restarted")

// Administrator is what runs with administrator rights. It returns the exit
// code, an error number of Windows.
func Administrator(action, person string, payload fs.FS) int {
	var err error
	switch action {
	case administratorAllow:
		err = allowAll(person, payload)
	case administratorUndo:
		err = undoAll(person)
	default:
		return int(windows.ERROR_INVALID_PARAMETER)
	}
	var code syscall.Errno
	switch {
	case err == nil:
		return 0
	case errors.As(err, &code) && code != 0:
		return int(code)
	}
	return int(windows.ERROR_INSTALL_FAILURE)
}

func allowAll(person string, payload fs.FS) error {
	found, err := installedWinFsp()
	if err != nil {
		return err
	}
	var restart error
	if found.product == "" {
		// A folder only administrators may write to, so that nobody exchanges the
		// package before it runs.
		system, err := windows.GetSystemWindowsDirectory()
		if err != nil {
			return err
		}
		folder, err := protectedFolder(filepath.Join(system, "Temp"))
		if err != nil {
			return err
		}
		defer os.RemoveAll(folder)
		s := Setup{Payload: payload}
		msi := filepath.Join(folder, winFspPackage)
		if err := s.unpack(winFspPackage, msi); err != nil {
			return err
		}
		if restart = installer("/i", msi); restart != nil && !errors.Is(restart, syscall.Errno(restartNeeded)) {
			return restart
		}
		if found, err = installedWinFsp(); err != nil {
			return err
		}
		if found.product == "" {
			return windows.ERROR_INSTALL_FAILURE
		}
		key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, recordKey, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer key.Close()
		if err := key.SetStringValue(winFspRecord, found.product); err != nil {
			return err
		}
	}
	return errors.Join(service.ChangeWinFspSetting(true, person), restart)
}

// undoAll leaves everything as it is while somebody else on this computer has
// CodexFold. The record stays too, so that the last one takes it away.
func undoAll(person string) error {
	others, err := service.OthersUseCodexFold(person)
	if err == nil && !others {
		others, err = othersInstalled(registry.LOCAL_MACHINE, profileList, person)
	}
	if err != nil || others {
		return err
	}
	// The setting goes first: it can only be put back while WinFsp is there.
	if err := service.ChangeWinFspSetting(false, person); err != nil {
		return err
	}
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, recordKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	product, _, err := key.GetStringValue(winFspRecord)
	if err != nil {
		return errors.Join(err, key.Close())
	}
	found, err := installedWinFsp()
	// Another version was installed since, or another program needs this one.
	if err == nil && found.product == product && !usedByOthers() {
		err = installer("/x", product)
	}
	if err != nil && !errors.Is(err, syscall.Errno(restartNeeded)) {
		return errors.Join(err, key.Close())
	}
	if err := errors.Join(key.DeleteValue(winFspRecord), key.Close()); err != nil {
		return err
	}
	return registry.DeleteKey(registry.LOCAL_MACHINE, recordKey)
}

const profileList = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\ProfileList`

// othersInstalled reports whether somebody else has installed CodexFold here,
// also if they have not turned it on yet.
func othersInstalled(root registry.Key, list, person string) (bool, error) {
	key, err := registry.OpenKey(root, list, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return false, err
	}
	defer key.Close()
	people, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return false, err
	}
	for _, other := range people {
		if strings.EqualFold(other, person) {
			continue
		}
		profile, err := registry.OpenKey(key, other, registry.QUERY_VALUE)
		if err != nil {
			return false, err
		}
		folder, _, err := profile.GetStringValue("ProfileImagePath")
		_ = profile.Close()
		if err == nil {
			folder, err = registry.ExpandString(folder)
		}
		if err == nil && exists(filepath.Join(folder, `AppData\Local\Programs\CodexFold`, commandProgram)) {
			return true, nil
		}
	}
	return false, nil
}

// usedByOthers reports whether another program registered itself with WinFsp,
// as SSHFS-Win and rclone do.
func usedByOthers() bool {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\WinFsp\Services`, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return false
	}
	defer key.Close()
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return true
	}
	for _, name := range names {
		// The samples that come with WinFsp.
		if !strings.HasPrefix(name, "memfs") && !strings.HasPrefix(name, "ntptfs") && !strings.HasPrefix(name, "airfs") {
			return true
		}
	}
	return false
}

func installer(action, what string) error {
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	err = exec.Command(filepath.Join(system, "msiexec.exe"), action, what, "/qn", "/norestart").Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return syscall.Errno(exit.ExitCode())
	}
	return err
}

// protectedFolder makes a new folder in parent for administrators and the
// system only.
func protectedFolder(parent string) (string, error) {
	descriptor, err := windows.SecurityDescriptorFromString("O:BAD:P(A;OICI;FA;;;BA)(A;OICI;FA;;;SY)")
	if err != nil {
		return "", err
	}
	security := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
	security.Length = uint32(unsafe.Sizeof(*security))
	unique, err := windows.GenerateGUID()
	if err != nil {
		return "", err
	}
	folder := filepath.Join(parent, "codexfold-"+unique.String())
	name, err := windows.UTF16PtrFromString(folder)
	if err != nil {
		return "", err
	}
	// It fails if the folder exists, so nobody can have prepared it.
	return folder, windows.CreateDirectory(name, security)
}

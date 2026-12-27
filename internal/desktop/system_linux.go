package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const windowNeeds = "windowNeedsWebKit"

func systemLanguage() Language {
	first := func(names ...string) string {
		for _, name := range names {
			value, _, _ := strings.Cut(os.Getenv(name), ":")
			if value != "" {
				return value
			}
		}
		return ""
	}
	// LANGUAGE counts only when a language is set at all.
	reads := first("LC_ALL", "LC_MESSAGES", "LANG")
	if reads != "" && reads != "C" && reads != "C.UTF-8" && reads != "POSIX" {
		reads = first("LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG")
	}
	return NewLanguage(reads, first("LC_ALL", "LC_TIME", "LANG"))
}

// folderOf is a folder of the XDG base directories.
func folderOf(variable, fallback string) string {
	if folder := os.Getenv(variable); filepath.IsAbs(folder) {
		return folder
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, fallback)
}

func stateFolder() string {
	return filepath.Join(folderOf("XDG_STATE_HOME", ".local/state"), "codexfold")
}

func socketPath() string {
	if folder := os.Getenv("XDG_RUNTIME_DIR"); filepath.IsAbs(folder) {
		return filepath.Join(folder, "codexfold-app.sock")
	}
	return filepath.Join(stateFolder(), "app.sock")
}

func openFolder(path string) {
	command := exec.Command("xdg-open", path)
	if command.Start() == nil {
		go func() { _ = command.Wait() }()
	}
}

func hideConsole(*exec.Cmd) {}

func entryPath() string {
	return filepath.Join(folderOf("XDG_DATA_HOME", ".local/share"), "applications", "codexfold.desktop")
}

func iconPath() string {
	return filepath.Join(folderOf("XDG_DATA_HOME", ".local/share"), "icons", "hicolor", "scalable", "apps", "codexfold.svg")
}

func loginPath() string {
	return filepath.Join(folderOf("XDG_CONFIG_HOME", ".config"), "autostart", "codexfold.desktop")
}

// Install adds the app to the app list and starts the tray icon at login. It
// returns every file it added.
func Install(program string) ([]string, error) {
	quoted := `"` + strings.NewReplacer(`\`, `\\\\`, `"`, `\\"`, "`", "\\\\`", "$", `\\$`, "%", "%%").Replace(program) + `"`
	entry := func(arguments, more string) []byte {
		return fmt.Appendf(nil, `[Desktop Entry]
Type=Application
Name=CodexFold
Comment=See how much space your folded Codex sessions save
Comment[zh_CN]=看看折叠会话省了多少空间
Comment[zh_TW]=看看折疊工作階段省了多少空間
Exec=%s%s
Icon=codexfold
Terminal=false
StartupWMClass=codexfold
%s`, quoted, arguments, more)
	}
	files := []struct {
		path string
		data []byte
	}{
		{iconPath(), []byte(iconSVG)},
		{entryPath(), entry("", "Categories=Utility;Development;\n")},
		{loginPath(), entry(" --hidden", "NoDisplay=true\nX-GNOME-Autostart-enabled=true\n")},
	}
	var added []string
	for _, file := range files {
		if err := writeFile(file.path, file.data); err != nil {
			return added, err
		}
		added = append(added, file.path)
	}
	return added, nil
}

// lasting is where this program can stay. Nobody expects one they started from
// a download folder to be needed there, so then it is copied next to where
// setting up puts codexfold.
func lasting(program string) (string, error) {
	if slices.Contains(filepath.SplitList(os.Getenv("PATH")), filepath.Dir(program)) {
		return program, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	place := filepath.Join(home, ".local", "bin", "codexfold-app")
	if place == program {
		return place, nil
	}
	data, err := os.ReadFile(program)
	if err == nil {
		err = writeFile(place, data)
	}
	if err == nil {
		err = os.Chmod(place, 0o755)
	}
	return place, err
}

// Remove takes away what Install added and what the app kept.
func Remove() ([]string, error) {
	return removeAll(loginPath(), entryPath(), iconPath(), stateFolder())
}

// Start runs the app on its own, so it outlives the terminal it was installed
// from.
func Start(program string, arguments ...string) error {
	command := exec.Command(program, arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return command.Start()
}

// Prepare is for Windows.
func Prepare() {}

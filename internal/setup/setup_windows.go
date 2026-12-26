// Package setup installs, updates and removes CodexFold on Windows. It does
// what docs/install.md describes with the same commands, so that a person needs
// none of them.
package setup

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/service"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	label          = "com.codexfold.fs"
	commandProgram = "codexfold.exe"
	keeperProgram  = "codexfold-service.exe"
	appProgram     = "codexfold-app.exe"
	// RemoverProgram is this program again without the programs it installs.
	RemoverProgram = "codexfold-uninstall.exe"
	licenses       = "LICENSES.txt"
	uninstallKey   = `Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexFold`
)

// UI is how the setup talks to the person.
type UI interface {
	// Busy shows what happens now.
	Busy(text string)
	// Wait shows page until done is true. It returns false when the person
	// gives up first.
	Wait(page Page, done func() bool) bool
	// Ask shows page and returns whether the person chose its button.
	Ask(page Page) bool
}

// Setup is one run.
type Setup struct {
	Version string
	Payload fs.FS // the programs and WinFsp, each packed with gzip
	Words   Words
	UI      UI
	Log     io.Writer

	folder string
	home   string
}

// ErrStopped means that the person did not want to go on. Nothing has changed.
var ErrStopped = errors.New("stopped")

func (s *Setup) prepare() error {
	// A new account does not have this folder yet.
	programs, err := windows.KnownFolderPath(windows.FOLDERID_UserProgramFiles, windows.KF_FLAG_DONT_VERIFY)
	if err != nil {
		return err
	}
	s.folder = filepath.Join(programs, "CodexFold")
	if s.home, err = codexHome(); err != nil {
		return err
	}
	if s.Log == nil {
		s.Log = io.Discard
	}
	return nil
}

// Places returns where the programs and the folded copies go.
func Places() (programs, folded string) {
	var s Setup
	if s.prepare() != nil {
		return "", ""
	}
	return s.folder, filepath.Join(s.home, "fold-store")
}

// codexHome is the folder of Codex the service was installed for, or the one
// it would be installed for.
func codexHome() (string, error) {
	if path, err := definitionPath(); err != nil {
		return "", err
	} else if arguments, err := service.DefinitionArguments(service.PlatformWindows, path); err == nil {
		for i, argument := range arguments[:max(len(arguments)-1, 0)] {
			if argument == "--codex-home" {
				return arguments[i+1], nil
			}
		}
	}
	if home := os.Getenv("CODEX_HOME"); home != "" {
		return filepath.Abs(home)
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".codex"), err
}

func definitionPath() (string, error) {
	return service.WindowsAdapter{}.DefinitionPath(label)
}

// installedProgram returns where the service runs codexfold.exe from, or "".
func installedProgram() (string, error) {
	path, err := definitionPath()
	if err != nil {
		return "", err
	}
	program, err := service.DefinitionBinary(service.PlatformWindows, path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return program, err
}

// InstalledVersion returns the version this setup installed before, or "".
func InstalledVersion() string {
	key, err := registry.OpenKey(registry.CURRENT_USER, uninstallKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer key.Close()
	version, _, _ := key.GetStringValue("DisplayVersion")
	return version
}

// Install installs CodexFold, or brings what is installed to this version.
func (s *Setup) Install(ctx context.Context) error {
	release, err := s.alone()
	if err != nil {
		return err
	}
	defer release()
	if err := s.prepare(); err != nil {
		return err
	}
	program, err := installedProgram()
	if err != nil {
		return err
	}
	if err := s.codexClosed(); err != nil {
		return err
	}
	s.UI.Busy(s.Words.Text("busyWinFsp"))
	if err := s.allowWinFsp(); err != nil {
		return err
	}
	if program != "" && strings.EqualFold(filepath.Dir(program), s.folder) {
		err = s.update(ctx, program)
	} else {
		err = s.install(ctx, program == "")
	}
	if err != nil {
		return err
	}
	return s.register()
}

func (s *Setup) install(ctx context.Context, fresh bool) (result error) {
	s.UI.Busy(s.Words.Text("busyPrograms"))
	_ = s.run(ctx, appProgram, "quit")
	if fresh {
		defer func() {
			if result != nil {
				// The person's folders are back before this returns, or it says so.
				result = errors.Join(result, s.takeAway(context.WithoutCancel(ctx)))
			}
		}()
	}
	for _, name := range []string{commandProgram, keeperProgram, appProgram, RemoverProgram, licenses} {
		if err := s.unpack(name, filepath.Join(s.folder, name)); err != nil {
			return err
		}
	}
	s.UI.Busy(s.Words.Text("busyStart"))
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return err
	}
	if err := s.run(ctx, commandProgram, "fs", "service", "install", "--apply", "--canonical-namespace"); err != nil {
		return err
	}
	if err := s.run(ctx, commandProgram, "fs", "namespace", "activate", "--apply"); err != nil {
		return err
	}
	if fresh {
		// It is no reason to undo everything: the log says it, and the window
		// has the switch. Removing CodexFold puts back what was there.
		_ = s.run(ctx, commandProgram, "codex-compression", "off")
	}
	return s.run(ctx, appProgram, "install")
}

// update leaves the service to the command that also puts the old programs back
// if the new ones do not start.
func (s *Setup) update(ctx context.Context, program string) error {
	s.UI.Busy(s.Words.Text("busyUpdate"))
	next := filepath.Join(s.folder, "update")
	if err := os.RemoveAll(next); err != nil {
		return err
	}
	defer os.RemoveAll(next)
	for _, name := range []string{commandProgram, keeperProgram, appProgram, RemoverProgram, licenses} {
		if err := s.unpack(name, filepath.Join(next, name)); err != nil {
			return err
		}
	}
	candidate := filepath.Join(next, commandProgram)
	if err := s.runProgram(ctx, candidate, "fs", "service", "update-binary", candidate, "--apply"); err != nil {
		return err
	}
	// One that was turned off by command comes back with its next setup.
	if err := s.run(ctx, commandProgram, "fs", "namespace", "activate", "--apply"); err != nil {
		return err
	}
	_ = s.run(ctx, appProgram, "quit")
	for _, name := range []string{appProgram, RemoverProgram, licenses} {
		if err := replaceProgram(filepath.Join(next, name), filepath.Join(s.folder, name)); err != nil {
			return err
		}
	}
	return s.run(ctx, appProgram, "install")
}

// replaceProgram waits for the old program to end.
func replaceProgram(from, to string) error {
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		err := os.Rename(from, to)
		if err == nil || time.Now().After(deadline) {
			return err
		}
	}
}

// Remove writes every session back as an ordinary file and takes away what
// Install added. Until every file is back it changes nothing else.
func (s *Setup) Remove(ctx context.Context) error {
	release, err := s.alone()
	if err != nil {
		return err
	}
	defer release()
	if err := s.prepare(); err != nil {
		return err
	}
	if err := s.codexClosed(); err != nil {
		return err
	}
	return s.takeAway(ctx)
}

func (s *Setup) takeAway(ctx context.Context) error {
	s.UI.Busy(s.Words.Text("busyRestore"))
	if s.active() {
		// Only the running service can write a session back.
		if mount := filepath.Join(s.home, "fold-fs"); service.ProbeMount(mount) != nil {
			definition, err := definitionPath()
			if err == nil {
				err = service.WindowsAdapter{}.Start(ctx, definition, mount)
			}
			if err != nil {
				return err
			}
		}
		if err := s.run(ctx, commandProgram, "fs", "restore-all", "--apply"); err != nil {
			return errors.Join(err, s.run(ctx, commandProgram, "fs", "restore-all", "--cancel"))
		}
	}
	s.UI.Busy(s.Words.Text("busyRemove"))
	definition, err := definitionPath()
	if err != nil {
		return err
	}
	installed := exists(definition)
	if installed {
		if err := s.run(ctx, commandProgram, "fs", "service", "stop", "--apply"); err != nil {
			return err
		}
	}
	if s.active() {
		if err := s.run(ctx, commandProgram, "fs", "namespace", "deactivate", "--apply", "--keep-winfsp-setting"); err != nil {
			return err
		}
	}
	// From here on Codex has its ordinary folders, and what fails is only left over.
	var left error
	if installed {
		left = errors.Join(left, service.RemoveWindowsService(definition))
	}
	if exists(filepath.Join(s.folder, appProgram)) {
		left = errors.Join(left, s.run(ctx, appProgram, "remove"))
	}
	left = errors.Join(left, s.removeStore())
	if err := s.restoreWinFsp(); err != nil {
		left = errors.Join(left, err)
	}
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		left = errors.Join(left, err)
	}
	return errors.Join(left, s.removePrograms())
}

// active reports whether the session folders of Codex lead into the mount.
func (s *Setup) active() bool {
	target, err := os.Readlink(filepath.Join(s.home, "sessions"))
	return err == nil && strings.EqualFold(filepath.Clean(target), filepath.Join(s.home, "fold-fs", "sessions"))
}

// removeStore deletes the folded copies. It runs only after every file is back,
// and keeps files that were never folded, should any be left there.
func (s *Setup) removeStore() error {
	if s.active() {
		return errors.New("the session folders still lead into CodexFold")
	}
	native := filepath.Join(s.home, "fold-native")
	left := ""
	var folders []string
	err := filepath.WalkDir(native, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil && !entry.IsDir() {
			left = path
			return fs.SkipAll
		}
		folders = append(folders, path)
		return err
	})
	if err != nil {
		return err
	}
	if left != "" {
		return fmt.Errorf("%s still holds a session, so it and fold-store stay", left)
	}
	// Only empty folders go, so a file that arrives now stays too.
	for _, folder := range slices.Backward(folders) {
		if err := os.Remove(folder); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(s.home, "fold-store"))
}

// removePrograms deletes the programs. One that is just ending is waited for.
func (s *Setup) removePrograms() error {
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		err := os.RemoveAll(s.folder)
		if err == nil || time.Now().After(deadline) {
			return err
		}
	}
}

// register puts CodexFold in the list of installed apps, where it is removed.
func (s *Setup) register() error {
	key, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer key.Close()
	remover := filepath.Join(s.folder, RemoverProgram)
	for name, value := range map[string]string{
		"DisplayName": "CodexFold", "DisplayVersion": s.Version, "Publisher": "CodexFold",
		"DisplayIcon": remover, "InstallLocation": s.folder, "URLInfoAbout": "https://github.com/jstar0/codexfold",
		"UninstallString": `"` + remover + `"`, "QuietUninstallString": `"` + remover + `" --quiet`,
	} {
		if err := key.SetStringValue(name, value); err != nil {
			return err
		}
	}
	var size uint32
	entries, err := os.ReadDir(s.folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil {
			size += uint32(info.Size() / 1024)
		}
	}
	return errors.Join(key.SetDWordValue("EstimatedSize", size), key.SetDWordValue("NoModify", 1), key.SetDWordValue("NoRepair", 1))
}

func (s *Setup) unpack(name, target string) error {
	source, err := s.Payload.Open(name + ".gz")
	if err != nil {
		return fmt.Errorf("this setup is incomplete: %w", err)
	}
	defer source.Close()
	content, err := gzip.NewReader(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	part := target + ".part"
	file, err := os.Create(part)
	if err != nil {
		return err
	}
	_, err = io.Copy(file, content)
	if err = errors.Join(err, file.Sync(), file.Close()); err == nil {
		err = replaceProgram(part, target)
	}
	if err != nil {
		_ = os.Remove(part)
	}
	return err
}

func (s *Setup) run(ctx context.Context, program string, arguments ...string) error {
	return s.runProgram(ctx, filepath.Join(s.folder, program), arguments...)
}

// runProgram runs a program without a window. What it prints goes to the log
// and, when it fails, the end of it into the error.
func (s *Setup) runProgram(ctx context.Context, program string, arguments ...string) error {
	if !exists(program) {
		return fmt.Errorf("%s is missing", program)
	}
	fmt.Fprintf(s.Log, "> %s %s\n", filepath.Base(program), strings.Join(arguments, " "))
	command := exec.CommandContext(ctx, program, arguments...)
	command.Env = append(os.Environ(), "CODEX_HOME="+s.home)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	// The tray icon keeps running and has these open, so they are files: a pipe
	// would be waited for as long as it runs.
	output, err := os.CreateTemp("", "codexfold-setup-*.txt")
	if err != nil {
		return err
	}
	defer os.Remove(output.Name())
	defer output.Close()
	command.Stdout, command.Stderr = output, output
	runErr := command.Run()
	text, err := os.ReadFile(output.Name())
	if err != nil {
		return errors.Join(runErr, err)
	}
	_, _ = s.Log.Write(text)
	if runErr == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(text)), "\n")
	return fmt.Errorf("%s: %w: %s", strings.Join(append([]string{filepath.Base(program)}, arguments...), " "), runErr, strings.TrimSpace(lines[len(lines)-1]))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

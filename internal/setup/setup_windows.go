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

	"github.com/jstar0/codexfold/internal/nsroots"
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
)

// Tests replace these.
var (
	uninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\CodexFold`
	mounted      = func(mount string) bool { return service.ProbeMount(mount) == nil }
	startService = service.WindowsAdapter{}.Start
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
	Silent  bool // nobody is there to see a window
	// Moved is a program that could not be deleted because it still runs.
	Moved string
	// Deleted are the sessions that were only in the store and that the person
	// let go with it.
	Deleted []string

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
	return nsroots.Load(s.home)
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

// Install copies the programs and opens CodexFold, whose first window asks for
// the rest and turns it on. One that is in use already is brought to this
// version instead.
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
	inUse := s.linked()
	if inUse {
		if err := s.codexClosed(); err != nil {
			return err
		}
	}
	known := InstalledVersion() != ""
	s.UI.Busy(s.Words.Text("busyWinFsp"))
	if err := s.allowWinFsp(); err != nil {
		return err
	}
	if inUse && strings.EqualFold(filepath.Dir(program), s.folder) {
		err = s.update(ctx)
	} else {
		err = s.install(ctx, program != "", inUse)
	}
	if err == nil {
		err = s.register()
	}
	if err != nil && !known && !inUse {
		// No session is touched yet, so only what was copied has to go.
		err = errors.Join(err, s.removeInstalled(context.WithoutCancel(ctx)))
	}
	return err
}

// install puts the programs into their folder. A service that somebody set up by
// command goes on with them if its folders are in use, or ends if they are not.
func (s *Setup) install(ctx context.Context, hasService, inUse bool) error {
	s.UI.Busy(s.Words.Text("busyPrograms"))
	if exists(filepath.Join(s.folder, appProgram)) {
		_ = s.run(ctx, appProgram, "quit")
	}
	if hasService && !inUse {
		if err := s.endService(ctx); err != nil {
			return err
		}
	}
	for _, name := range []string{commandProgram, keeperProgram, appProgram, RemoverProgram, licenses} {
		if err := s.unpack(name, filepath.Join(s.folder, name)); err != nil {
			return err
		}
	}
	if inUse {
		s.UI.Busy(s.Words.Text("busyStart"))
		if err := s.run(ctx, commandProgram, "fs", "service", "install", "--apply", "--canonical-namespace"); err != nil {
			return err
		}
	}
	return s.openApp(ctx)
}

// openApp adds the app to the Start menu and opens its window. A silent
// installation only gets the tray icon.
func (s *Setup) openApp(ctx context.Context) error {
	if s.Silent {
		return s.run(ctx, appProgram, "install", "--hidden")
	}
	return s.run(ctx, appProgram, "install")
}

// update leaves the service to the command that also puts the old programs back
// if the new ones do not start.
func (s *Setup) update(ctx context.Context) error {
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
	_ = s.run(ctx, appProgram, "quit")
	for _, name := range []string{appProgram, RemoverProgram, licenses} {
		if err := replaceProgram(filepath.Join(next, name), filepath.Join(s.folder, name)); err != nil {
			return err
		}
	}
	return s.openApp(ctx)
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

// takeAway can be repeated after it failed or was cut off at any point.
func (s *Setup) takeAway(ctx context.Context) error {
	// Asked before anything changes. If the sessions cannot be named now, the
	// rest goes on: the store is only deleted once they can.
	if sessions, _ := s.onlyInStore(ctx); len(sessions) != 0 {
		if err := s.mayDelete(sessions); err != nil {
			if s.Silent {
				return err
			}
			return ErrStopped // The person has just read it.
		}
	}
	s.UI.Busy(s.Words.Text("busyRestore"))
	if s.linked() || s.interrupted() {
		// Turning on or off may have been cut off with some folders moved.
		if err := s.run(ctx, commandProgram, "fs", "namespace", "recover", "--apply"); err != nil {
			return err
		}
	}
	folded, err := s.folded()
	if err != nil {
		return err
	}
	if s.linked() || len(folded) != 0 {
		if err := s.restore(ctx); err != nil {
			return err
		}
	}
	s.UI.Busy(s.Words.Text("busyRemove"))
	definition, err := definitionPath()
	if err != nil {
		return err
	}
	if exists(definition) {
		if err := s.run(ctx, commandProgram, "fs", "service", "stop", "--apply"); err != nil {
			return err
		}
	}
	if s.linked() {
		if err := s.run(ctx, commandProgram, "fs", "namespace", "deactivate", "--apply", "--keep-winfsp-setting"); err != nil {
			return errors.Join(err, s.serveAgain(ctx, definition))
		}
	}
	// From here on Codex has its ordinary folders. The app reads what is in the
	// store. The store goes next: should it have to stay, so do the programs
	// that can read it, and the list of apps still has CodexFold to try again.
	if exists(filepath.Join(s.folder, appProgram)) {
		_ = s.run(ctx, appProgram, "quit")
	}
	if err := s.removeStore(ctx); err != nil {
		return err
	}
	var left error
	if exists(definition) {
		left = errors.Join(left, service.RemoveWindowsService(definition))
	}
	return errors.Join(left, s.removeInstalled(ctx))
}

// removeInstalled takes away everything that no session needs.
func (s *Setup) removeInstalled(ctx context.Context) error {
	var left error
	if exists(filepath.Join(s.folder, appProgram)) {
		left = s.run(ctx, appProgram, "remove")
	}
	left = errors.Join(left, s.restoreWinFsp())
	if err := registry.DeleteKey(registry.CURRENT_USER, uninstallKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		left = errors.Join(left, err)
	}
	return errors.Join(left, s.removePrograms())
}

// restore writes every session back. The service helps if it can run, and
// restore-all does without it if not.
func (s *Setup) restore(ctx context.Context) error {
	if mount := filepath.Join(s.home, "fold-fs"); !mounted(mount) {
		definition, err := definitionPath()
		if err == nil {
			err = startService(ctx, definition, mount)
		}
		if err != nil {
			fmt.Fprintf(s.Log, "the service did not start: %v\n", err)
		}
	}
	err := s.run(ctx, commandProgram, "fs", "restore-all", "--apply")
	if err == nil {
		// That takes a while, long enough to open Codex again. It would lose
		// its sessions with the service.
		err = s.codexClosed()
	}
	if err != nil {
		return errors.Join(err, s.run(context.WithoutCancel(ctx), commandProgram, "fs", "restore-all", "--cancel"))
	}
	return nil
}

// serveAgain starts the service again if Codex still needs it.
func (s *Setup) serveAgain(ctx context.Context, definition string) error {
	if !s.linked() {
		return nil
	}
	return errors.Join(service.WindowsAdapter{}.Start(ctx, definition, filepath.Join(s.home, "fold-fs")),
		s.run(ctx, commandProgram, "fs", "restore-all", "--cancel"))
}

// endService takes away a service that no session folder leads to.
func (s *Setup) endService(ctx context.Context) error {
	definition, err := definitionPath()
	if err != nil {
		return err
	}
	return errors.Join(service.WindowsAdapter{}.Stop(ctx, definition), service.RemoveWindowsService(definition))
}

// removePrograms deletes the programs. One that is just ending is waited for. The
// uninstaller waits for this copy of itself and so still runs: Windows does not
// delete it, but lets it be moved out of the way.
func (s *Setup) removePrograms() error {
	remover := filepath.Join(s.folder, RemoverProgram)
	if err := os.Remove(remover); err != nil && !errors.Is(err, os.ErrNotExist) {
		if s.Moved, err = moveAside(remover); err != nil {
			return err
		}
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		err := os.RemoveAll(s.folder)
		if err == nil || time.Now().After(deadline) {
			return err
		}
	}
}

// moveAside puts a program that runs next to this one, where it is deleted with
// it, or next to its folder if that is on another drive.
func moveAside(program string) (string, error) {
	const name = "codexfold-uninstall-old.exe"
	own, err := os.Executable()
	if err != nil {
		return "", err
	}
	moved := filepath.Join(filepath.Dir(own), name)
	if os.Rename(program, moved) == nil {
		return moved, nil
	}
	moved = filepath.Join(filepath.Dir(filepath.Dir(program)), name)
	return moved, os.Rename(program, moved)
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
	_, err := s.output(ctx, program, arguments...)
	return err
}

// output is runProgram and returns what the program printed as its answer.
func (s *Setup) output(ctx context.Context, program string, arguments ...string) ([]byte, error) {
	if !exists(program) {
		return nil, fmt.Errorf("%s is missing", program)
	}
	fmt.Fprintf(s.Log, "> %s %s\n", filepath.Base(program), strings.Join(arguments, " "))
	command := exec.CommandContext(ctx, program, arguments...)
	command.Env = append(os.Environ(), "CODEX_HOME="+s.home)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	// The tray icon keeps running and has these open, so they are files: a pipe
	// would be waited for as long as it runs.
	var files [2]*os.File
	for i := range files {
		file, err := os.CreateTemp("", "codexfold-setup-*.txt")
		if err != nil {
			return nil, err
		}
		defer os.Remove(file.Name())
		defer file.Close()
		files[i] = file
	}
	command.Stdout, command.Stderr = files[0], files[1]
	runErr := command.Run()
	answer, answerErr := os.ReadFile(files[0].Name())
	messages, err := os.ReadFile(files[1].Name())
	if err := errors.Join(answerErr, err); err != nil {
		return nil, errors.Join(runErr, err)
	}
	_, _ = s.Log.Write(slices.Concat(answer, messages))
	if runErr == nil {
		return answer, nil
	}
	lines := strings.Split(strings.TrimSpace(string(slices.Concat(answer, messages))), "\n")
	return answer, fmt.Errorf("%s: %w: %s", strings.Join(append([]string{filepath.Base(program)}, arguments...), " "), runErr, strings.TrimSpace(lines[len(lines)-1]))
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

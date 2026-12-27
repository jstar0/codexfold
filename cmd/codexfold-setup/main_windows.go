// codexfold-setup installs and updates CodexFold on Windows with one question
// for administrator rights. Built without the programs it installs, it is
// codexfold-uninstall.exe. scripts/build-windows-setup.sh builds both.
package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/jstar0/codexfold/internal/desktop"
	"github.com/jstar0/codexfold/internal/setup"
	"golang.org/x/sys/windows"
)

var Version = "dev"

//go:embed payload
var embedded embed.FS

const quietFlag = "--quiet"

func main() {
	runtime.LockOSThread() // the window belongs to the first thread
	payload, _ := fs.Sub(embedded, "payload")
	if len(os.Args) == 4 && os.Args[1] == setup.AdministratorFlag {
		os.Exit(setup.Administrator(os.Args[2], os.Args[3], payload))
	}
	desktop.Prepare()
	quiet := len(os.Args) == 2 && os.Args[1] == quietFlag
	if len(os.Args) > 1 && !quiet {
		fmt.Println("CodexFold setup", Version, "\n\nWithout anything after it, it opens a window. "+quietFlag+" asks nothing.")
		os.Exit(2)
	}
	_, err := fs.Stat(payload, "codexfold.exe.gz")
	removing := err != nil
	if removing {
		if code, moved, err := continueElsewhere(); err != nil {
			exit(err)
		} else if moved {
			os.Exit(code)
		}
	}

	logPath := filepath.Join(os.TempDir(), "codexfold-setup.log")
	log, err := os.Create(logPath)
	if err != nil {
		exit(err)
	}
	s := &setup.Setup{Version: Version, Payload: payload, Words: setup.WordsFor(desktop.SystemLanguage().Tag), Log: log, Silent: quiet}
	if quiet {
		s.UI, s.Log = silent{}, io.MultiWriter(log, os.Stdout)
		if removing {
			err = s.Remove(context.Background())
		} else {
			err = s.Install(context.Background())
		}
	} else {
		dialog := &setup.Dialog{Words: s.Words}
		s.UI = dialog
		if windowErr := dialog.Run(func() { err = converse(s, removing, logPath) }); windowErr != nil {
			exit(windowErr)
		}
	}
	if err != nil {
		fmt.Fprintln(log, "error:", err)
	}
	_ = log.Close()
	if removing {
		removeThisCopy(s.Moved)
	}
	exit(err)
}

func exit(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// converse leads a person through it.
func converse(s *setup.Setup, removing bool, logPath string) error {
	words := s.Words
	if startedAsAdministrator() {
		s.UI.Ask(setup.Page{Title: words.Text("failedInstall"), Text: words.Text("elevated"), Trouble: true})
		return setup.ErrStopped
	}
	work, failed := s.Install, "failedInstall"
	var first, done setup.Page // after installing, the window of CodexFold goes on
	switch {
	case removing:
		work, failed = s.Remove, "failedRemove"
		first = setup.Page{Title: words.Text("removeTitle"), Text: words.Text("removeText"), Button: words.Text("remove")}
		done = setup.Page{Title: words.Text("removedTitle"), Text: words.Text("removedText")}
	case setup.InstalledVersion() != "":
		failed = "failedUpdate"
		first = setup.Page{Title: words.Text("updateTitle", s.Version), Text: words.Text("updateText"), Button: words.Text("update"), Note: words.Text("winFspNote")}
		done = setup.Page{Title: words.Text("updatedTitle"), Text: words.Text("updatedText"), Note: words.Text("winFspNote")}
	default:
		programs, folded := setup.Places()
		first = setup.Page{Title: words.Text("installTitle", s.Version), Text: words.Text("installText"), Button: words.Text("install"),
			More: words.Text("moreText", programs, folded), Note: words.Text("winFspNote"), Shield: setup.NeedsAdministrator()}
		if first.Shield {
			first.Text += "\n\n" + words.Text("adminText")
		}
	}
	for {
		if !s.UI.Ask(first) {
			return setup.ErrStopped
		}
		err := work(context.Background())
		var problem setup.Problem
		switch {
		case err == nil:
			if len(s.Deleted) != 0 {
				done.Text = words.Text("removedSome", len(s.Deleted))
			}
			if done.Title != "" {
				s.UI.Ask(done)
			}
			return nil
		case errors.Is(err, setup.ErrStopped):
			continue // Nothing has changed, so the first page is still true.
		case errors.As(err, &problem):
			s.UI.Ask(setup.Page{Title: words.Text(failed), Text: problem.Text, Trouble: true})
		default:
			s.UI.Ask(setup.Page{Title: words.Text(failed), Text: words.Text("failedText", logPath), More: err.Error(), Trouble: true})
		}
		return err
	}
}

// silent answers for nobody: it goes on where that is safe and stops where a
// person has to do something.
type silent struct{}

func (silent) Busy(text string)    { fmt.Println(text) }
func (silent) Ask(setup.Page) bool { return false }
func (silent) Wait(page setup.Page, done func() bool) bool {
	for end := time.Now().Add(page.Patience); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if done() {
			return true
		}
	}
	return false
}

// startedAsAdministrator reports that Windows gave this process more rights than
// the person's other programs have. What it installs would belong to those.
func startedAsAdministrator() bool {
	var kind, size uint32
	const elevationType, full = 18, 2 // TokenElevationType, TokenElevationTypeFull
	err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), elevationType, (*byte)(unsafe.Pointer(&kind)), 4, &size)
	return err == nil && kind == full
}

// continueElsewhere lets a copy do the work when this program is in the folder
// that is about to go. It waits for the copy, so that whoever started this one
// knows when everything is done, and how it went.
func continueElsewhere() (code int, moved bool, err error) {
	program, err := os.Executable()
	if err != nil {
		return 0, false, err
	}
	programs, _ := setup.Places()
	if !strings.EqualFold(filepath.Dir(program), programs) {
		return 0, false, nil
	}
	folder, err := os.MkdirTemp("", copyFolder)
	if err != nil {
		return 0, false, err
	}
	content, err := os.ReadFile(program)
	if err != nil {
		return 0, false, err
	}
	other := filepath.Join(folder, setup.RemoverProgram)
	if err := os.WriteFile(other, content, 0o700); err != nil {
		return 0, false, err
	}
	// Windows does not delete the folder a program works in.
	if err := os.Chdir(filepath.Dir(folder)); err != nil {
		return 0, false, err
	}
	command := exec.Command(other, os.Args[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	err = command.Run()
	if command.ProcessState == nil {
		return 0, false, err
	}
	return command.ProcessState.ExitCode(), true, nil
}

const copyFolder = "codexfold-uninstall-"

// removeThisCopy deletes the copy continueElsewhere made, and the original that
// was moved out of its folder, once both have ended.
func removeThisCopy(moved string) {
	program, err := os.Executable()
	folder := filepath.Dir(program)
	if err != nil || !strings.HasPrefix(filepath.Base(folder), copyFolder) {
		return
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return
	}
	also := ""
	if moved != "" && !strings.EqualFold(filepath.Dir(moved), folder) {
		also = ` & del /f /q "` + moved + `"`
	}
	command := exec.Command(filepath.Join(system, "cmd.exe"))
	command.Dir = system
	command.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW,
		CmdLine: `cmd.exe /d /c ping -n 3 127.0.0.1 >nul & rmdir /s /q "` + folder + `"` + also}
	_ = command.Start()
}

//go:build linux || windows

// codexfold-app is the CodexFold tray icon and window on Linux and Windows.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/jstar0/codexfold/internal/desktop"
)

var Version = "dev"

const usage = `CodexFold shows how much space your folded Codex sessions save.

  codexfold-app            open the window
  codexfold-app install    add it to the app list and start the tray icon at login
  codexfold-app remove     take away everything "install" added
  codexfold-app quit       end the tray icon, for example before an update
`

func main() {
	// Windows and GTK want their calls from the first thread.
	runtime.LockOSThread()
	desktop.Prepare()
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	if err := run(command); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(command string) error {
	switch command {
	case "", "--hidden":
		return desktop.Run(Version, command != "")
	case "--window":
		os.Exit(desktop.RunWindow(len(os.Args) > 2))
	case "install":
		return install(os.Args[2:])
	case "remove":
		desktop.Quit()
		removed, err := desktop.Remove()
		list(os.Stdout, "Removed", removed)
		return err
	case "quit":
		if !desktop.Quit() {
			fmt.Println("CodexFold is not running.")
		}
	case "--version":
		fmt.Println("codexfold-app version", Version)
	case "help", "--help", "-h":
		fmt.Print(usage)
	default:
		return errors.New("unknown command: " + command + "\n\n" + usage)
	}
	return nil
}

// install takes "--hidden" from an installer that nobody watches: only the tray
// icon starts then.
func install(how []string) error {
	if len(how) > 1 || len(how) == 1 && how[0] != "--hidden" {
		return errors.New("unknown option\n\n" + usage)
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return err
	}
	desktop.Quit() // an older one
	added, err := desktop.Install(program)
	list(os.Stdout, "Added", added)
	if err != nil {
		return err
	}
	return desktop.Start(program, how...)
}

func list(to io.Writer, word string, paths []string) {
	for _, path := range paths {
		fmt.Fprintln(to, word, path)
	}
}

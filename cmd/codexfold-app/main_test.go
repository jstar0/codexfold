//go:build linux || windows

package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/desktop"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--window" {
		main()
		return
	}
	os.Exit(m.Run())
}

// The real web view shows the page, the page answers, and the window goes away
// with the program that opened it. This needs a desktop, so it only runs when
// asked: CODEXFOLD_TEST_WINDOW=1.
func TestWindowOpens(t *testing.T) {
	if os.Getenv("CODEXFOLD_TEST_WINDOW") == "" {
		t.Skip("set CODEXFOLD_TEST_WINDOW=1 to open a window")
	}
	command := exec.Command(os.Args[0], "--window")
	command.Stderr = os.Stderr
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer time.AfterFunc(time.Minute, func() { _ = command.Process.Kill() }).Stop()
	line, _ := bufio.NewReader(output).ReadBytes('\n')
	var message struct {
		Do string `json:"do"`
	}
	if json.Unmarshal(line, &message) != nil || message.Do != "ready" {
		t.Errorf("the page said %q", line)
	}
	if _, err := io.WriteString(input, "{\"raise\":true}\n"); err != nil {
		t.Error(err)
	}
	_ = input.Close()
	if err := command.Wait(); err != nil {
		t.Error("the window ended with", err)
	}
}

// Everything "install" adds is gone after "remove".
func TestInstallAndRemove(t *testing.T) {
	if os.Getenv("CODEXFOLD_TEST_INSTALL") == "" {
		t.Skip("set CODEXFOLD_TEST_INSTALL=1 to add the app to this computer and remove it")
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	added, err := desktop.Install(program)
	if err != nil || len(added) != 3 {
		t.Fatal(added, err)
	}
	for _, path := range added {
		if _, err := os.Stat(path); filepath.IsAbs(path) && err != nil {
			t.Error(err)
		}
	}
	if _, err := desktop.Remove(); err != nil {
		t.Fatal(err)
	}
	for _, path := range added {
		if _, err := os.Stat(path); !os.IsNotExist(err) && filepath.IsAbs(path) {
			t.Error(path, "is still there")
		}
	}
	if again, err := desktop.Remove(); err != nil || len(again) != 0 {
		t.Error("removed twice:", again, err)
	}
}

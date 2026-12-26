package service

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/jstar0/codexfold/internal/nsroots"
	"golang.org/x/sys/windows"
)

// After fs namespace deactivate the next logon takes everything away, also when
// the store with the log is gone already.
func TestSupervisorRemovesWhatWasInstalled(t *testing.T) {
	for _, deactivated := range []bool{false, true} {
		root := t.TempDir()
		home, folder := filepath.Join(root, "codex"), filepath.Join(root, ".codexfold")
		for _, path := range []string{home, folder} {
			if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if deactivated {
			if err := os.WriteFile(filepath.Join(home, nsroots.RetiredMountFile), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		label := "com.codexfold.test-" + filepath.Base(filepath.Dir(root))
		data, err := json.Marshal(WindowsDefinition{
			Label: label, Program: filepath.Join(root, "codexfold.exe"), Arguments: []string{"--codex-home", home},
			Stdout: filepath.Join(home, "fold-store", "stdout.log"), Stderr: filepath.Join(home, "fold-store", "stderr.log"),
		})
		if err != nil {
			t.Fatal(err)
		}
		definition := filepath.Join(folder, label+".json")
		if err := os.WriteFile(definition, data, 0o600); err != nil {
			t.Fatal(err)
		}
		err = RunWindowsSupervisor(definition)
		_, statErr := os.Stat(folder)
		if deactivated && (err != nil || !os.IsNotExist(statErr)) {
			t.Fatalf("not removed: %v, %v", err, statErr)
		}
		if !deactivated && (err == nil || statErr != nil) {
			t.Fatalf("removed while Codex still uses the mount: %v, %v", err, statErr)
		}
		if !deactivated {
			continue
		}
		if err := RunWindowsSupervisor(definition); err != nil {
			t.Fatalf("a task without its definition: %v", err)
		}
	}
}

func TestProcessLockTellsItsOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service.lock")
	lock, err := AcquireProcessLock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if status, err := InspectProcessLock(path); err != nil || !status.Held || status.PID != os.Getpid() {
		t.Fatalf("status = %+v, %v", status, err)
	}
}

func TestWindowsTaskKeepsPathsAndRefusesWhatTheSchedulerWouldChange(t *testing.T) {
	const supervisor, definition = `C:\程序 & more\codexfold-service.exe`, `C:\Users\名字\.codexfold\a.json`
	for _, started := range []bool{true, false} {
		data, err := renderWindowsTask(supervisor, definition, started)
		if err != nil {
			t.Fatal(err)
		}
		units := make([]uint16, 0, len(data)/2)
		for index := 2; index+1 < len(data); index += 2 {
			units = append(units, uint16(data[index])|uint16(data[index+1])<<8)
		}
		text := string(utf16.Decode(units))
		for _, want := range []string{`C:\程序 &amp; more\codexfold-service.exe`, `&#34;` + definition + `&#34;`, "LeastPrivilege"} {
			if !bytes.Contains([]byte(text), []byte(want)) {
				t.Errorf("the task lacks %s", want)
			}
		}
		if got := bytes.Contains([]byte(text), []byte("<TimeTrigger>")); got != started {
			t.Errorf("started = %t, but always due = %t", started, got)
		}
	}
	for _, path := range []string{`C:\100%\a.exe`, `C:\$(Arg0)\a.exe`} {
		if _, err := renderWindowsTask(path, definition, true); err == nil {
			t.Errorf("%s was accepted", path)
		}
	}
}

// The supervisor has to end its service with Ctrl+Break, not kill it.
func TestSupervisorStopsItsServiceCleanly(t *testing.T) {
	root := t.TempDir()
	log, err := os.Create(filepath.Join(root, "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	stop, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(stop)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if data, _ := os.ReadFile(log.Name()); bytes.Contains(data, []byte("ready")) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		_ = windows.SetEvent(stop)
	}()
	t.Setenv(interruptHelper, "1")
	stopped, err := superviseOnce(WindowsDefinition{Program: os.Args[0], Arguments: []string{"-test.run=TestInterruptHelper"}}, stop, log, log, t.Logf)
	if err != nil || !stopped {
		t.Fatalf("stopped = %t, %v", stopped, err)
	}
	if data, err := os.ReadFile(log.Name()); err != nil || !bytes.Contains(data, []byte("ended cleanly")) {
		t.Fatalf("log = %q, %v", data, err)
	}
}

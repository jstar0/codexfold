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

// A start that goes on is never given up, one that failed is not waited for.
func TestStartWaitsAsLongAsItGoesOn(t *testing.T) {
	const interval = 60 * time.Millisecond
	for name, test := range map[string]struct {
		healthyAfter, failsAfter time.Duration
		wantError                bool
	}{
		"long start": {healthyAfter: 15 * interval, failsAfter: time.Hour},
		"failed":     {healthyAfter: time.Hour, failsAfter: 3 * interval, wantError: true},
	} {
		t.Run(name, func(t *testing.T) {
			begun := time.Now()
			status := func() Status {
				healthy := time.Since(begun) > test.healthyAfter
				return Status{DaemonRunning: healthy, MountHealthy: healthy}
			}
			starting := func() bool { return time.Since(begun) < test.failsAfter }
			err := waitWhileStarting(t.Context(), interval, interval, status, starting)
			if (err != nil) != test.wantError {
				t.Fatalf("after %s: %v", time.Since(begun), err)
			}
		})
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*interval)
	defer cancel()
	never := func() Status { return Status{} }
	if err := waitWhileStarting(ctx, interval, interval, never, func() bool { return true }); err == nil {
		t.Fatal("it went on although the caller gave up")
	}
}

// A task that was there before may be all that leads to folded sessions, so a
// failed start leaves it. One that this start made goes again.
func TestWindowsFailedStartKeepsAnEarlierTask(t *testing.T) {
	if os.Getenv("CODEXFOLD_RUN_WINFSP_TEST") == "" {
		t.Skip("set CODEXFOLD_RUN_WINFSP_TEST=1 to use the Task Scheduler")
	}
	grace := windowsStartGrace
	windowsStartGrace = 3 * time.Second
	defer func() { windowsStartGrace = grace }()
	root := t.TempDir()
	label := "com.codexfold.test-" + filepath.Base(filepath.Dir(root))
	defer func() { _ = deleteWindowsTask(context.Background(), label) }()
	// A supervisor that ends at once.
	ends, err := os.ReadFile(filepath.Join(windowsSystemDirectory(), "where.exe"))
	if err != nil {
		t.Fatal(err)
	}
	supervisor := filepath.Join(root, windowsSupervisorName)
	if err := os.WriteFile(supervisor, ends, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(WindowsDefinition{Label: label, Program: filepath.Join(root, "codexfold.exe"), Stderr: filepath.Join(root, "log")})
	if err != nil {
		t.Fatal(err)
	}
	definition := filepath.Join(root, label+".json")
	if err := os.WriteFile(definition, data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, installed := range []bool{false, true} {
		if installed {
			if err := createWindowsTask(t.Context(), label, supervisor, definition, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := (WindowsAdapter{}).Start(t.Context(), definition, filepath.Join(root, "mount")); err == nil {
			t.Fatal("a service that never started counts as started")
		}
		if got := windowsTaskExists(t.Context(), label); got != installed {
			t.Fatalf("installed before = %t, there afterwards = %t", installed, got)
		}
	}
}

// WinFsp and its setting stay while somebody else on the computer needs them.
func TestOtherPeopleWhoUseCodexFold(t *testing.T) {
	const me, other = "S-1-5-21-1-2-3-1001", "S-1-5-21-1-2-3-1002"
	root := t.TempDir()
	tasks, home := filepath.Join(root, "Tasks"), filepath.Join(root, "人 & codex")
	for _, folder := range []string{tasks, home} {
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	definition := filepath.Join(home, "definition.json")
	task, err := renderWindowsTask(filepath.Join(root, windowsSupervisorName), definition, false)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(WindowsDefinition{Label: "com.codexfold.fs", Program: `C:\codexfold.exe`, Arguments: []string{"--codex-home", home}})
	if err != nil {
		t.Fatal(err)
	}
	expect := func(when string, want bool) {
		t.Helper()
		if got, err := othersUseCodexFold(tasks, me); err != nil || got != want {
			t.Fatalf("%s: others = %t, %v; want %t", when, got, err, want)
		}
	}
	write(definition, data)
	write(filepath.Join(tasks, "Something else"), task)
	write(filepath.Join(tasks, windowsTaskName("com.codexfold.fs", me)), task)
	expect("only my own", false)
	theirs := filepath.Join(tasks, windowsTaskName("com.codexfold.fs", other))
	write(theirs, task)
	expect("another person", true)
	write(filepath.Join(home, nsroots.RetiredMountFile), nil)
	expect("another person who turned it off", false)
	if err := os.Remove(definition); err != nil {
		t.Fatal(err)
	}
	expect("another person who deleted it", false)
	write(theirs, []byte("unreadable"))
	expect("a task nobody can read", true)
	if _, err := othersUseCodexFold(filepath.Join(root, "missing"), me); err == nil {
		t.Fatal("a list that cannot be read counts as empty")
	}
}

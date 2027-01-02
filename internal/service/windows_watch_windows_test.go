package service

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/windows"
)

// TestWatchedServiceHelper holds the lock and answers like a service does, until
// it is told to hang. It mounts nothing.
func TestWatchedServiceHelper(t *testing.T) {
	folder := os.Getenv("CODEXFOLD_TEST_WATCHED")
	if folder == "" {
		t.Skip("only a helper")
	}
	if _, err := AcquireProcessLock(filepath.Join(folder, "store", "fs", "service.lock")); err != nil {
		t.Fatal(err)
	}
	mount := filepath.Join(folder, "mount")
	files, err := mountid.ShareOpenFiles(mount)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := mountid.New(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	answer := func() ([]byte, error) {
		if os.Getenv("CODEXFOLD_TEST_NO_MOUNT") != "" {
			return nil, os.ErrNotExist
		}
		return []byte(identity), nil
	}
	if _, err := mountid.Serve(mountid.Own{MountPoint: mount, Identity: answer}); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CODEXFOLD_TEST_OPEN") != "" {
		files.Opened(uint32(os.Getppid()))
	}
	if err := os.WriteFile(filepath.Join(folder, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for {
		time.Sleep(10 * time.Millisecond)
	}
}

// The supervisor ends a service that hangs, and gives it more time while a
// program has a file open.
func TestSupervisorEndsAServiceThatHangs(t *testing.T) {
	for name, test := range map[string]struct {
		open            string
		atLeast, atMost time.Duration
	}{
		"no file is open": {"", 1800 * time.Millisecond, 6 * time.Second},
		"a file is open":  {"yes", 6 * time.Second, 12 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			t.Setenv("CODEXFOLD_TEST_WATCHED", folder)
			t.Setenv("CODEXFOLD_TEST_OPEN", test.open)
			definition := WindowsDefinition{Program: os.Args[0], Arguments: []string{
				"-test.run=^TestWatchedServiceHelper$", "--",
				"--mount", filepath.Join(folder, "mount"), "--store", filepath.Join(folder, "store"), "--silence-limit", "1800ms",
			}}
			stop, err := windows.CreateEvent(nil, 1, 0, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer windows.CloseHandle(stop)
			suspended := make(chan time.Time, 1)
			go func() {
				for {
					time.Sleep(20 * time.Millisecond)
					if _, err := os.Stat(filepath.Join(folder, "ready")); err == nil {
						break
					}
				}
				time.Sleep(2 * time.Second) // It works, and is left alone.
				lock, err := InspectProcessLock(filepath.Join(folder, "store", "fs", "service.lock"))
				if err != nil || !lock.Held {
					t.Errorf("the service was ended although it works: %v", err)
					_ = windows.SetEvent(stop)
					return
				}
				suspended <- time.Now()
				if err := suspendProcess(lock.PID); err != nil {
					t.Error(err)
				}
			}()
			log, err := os.Create(filepath.Join(folder, "log"))
			if err != nil {
				t.Fatal(err)
			}
			defer log.Close()
			var said []string
			stopped, err := superviseOnce(definition, stop, log, log, func(format string, values ...any) { said = append(said, fmt.Sprintf(format, values...)) })
			if exitErr := new(exec.ExitError); stopped || !errors.As(err, &exitErr) {
				t.Fatalf("stopped = %t, %v", stopped, err)
			}
			if took := time.Since(<-suspended); took < test.atLeast || took > test.atMost {
				t.Errorf("ended after %s", took)
			}
			us := ""
			if test.open != "" {
				us = fmt.Sprintf("%s (process %d) had a file open", filepath.Base(os.Args[0]), os.Getpid())
			}
			if len(said) == 0 || !strings.Contains(said[len(said)-1], "is ended") || !strings.Contains(said[len(said)-1], us) {
				t.Errorf("said %q", said)
			}
		})
	}
}

// A service that answers on its pipe may still wait for its mount for ever.
func TestThePipeDoesNotAnswerForTheMount(t *testing.T) {
	for name, without := range map[string]string{"with a mount": "", "without a mount": "yes"} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			mount := filepath.Join(folder, "mount")
			if answered := askOnce(t, mount); answered {
				t.Error("nobody is there, and the mount answers")
			}
			command := exec.Command(os.Args[0], "-test.run=^TestWatchedServiceHelper$")
			command.Env = append(os.Environ(), "CODEXFOLD_TEST_WATCHED="+folder, "CODEXFOLD_TEST_NO_MOUNT="+without)
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(folder, "ready")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the helper did not start")
				}
			}
			if answered := askOnce(t, mount); answered != (without == "") {
				t.Errorf("the mount answers: %t", answered)
			}
		})
	}
}

func askOnce(t *testing.T, mount string) bool {
	t.Helper()
	// It has no command "fs look", and ends at once like one that has looked.
	answered, giveUp, err := askWindowsMount(os.Args[0], mount)
	if err != nil {
		t.Fatal(err)
	}
	defer giveUp()
	select {
	case served := <-answered:
		return served
	case <-time.After(10 * time.Second):
		t.Fatal("no answer")
		return false
	}
}

func suspendProcess(pid int) error {
	process, err := windows.OpenProcess(windows.PROCESS_SUSPEND_RESUME, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	if status, _, _ := windows.NewLazySystemDLL("ntdll.dll").NewProc("NtSuspendProcess").Call(uintptr(process)); status != 0 {
		return fmt.Errorf("suspend process %d: %#x", pid, status)
	}
	return nil
}

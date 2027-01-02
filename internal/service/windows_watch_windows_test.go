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
	if _, err := mountid.Serve(mountid.Own{MountPoint: mount, Identity: func() ([]byte, error) { return []byte(identity), nil }}); err != nil {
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

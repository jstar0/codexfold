//go:build !cgo

package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/windows"
)

const (
	ownMountHelper  = "CODEXFOLD_TEST_OWN_MOUNT"
	ignoreInterrupt = "CODEXFOLD_TEST_IGNORE_INTERRUPT"
)

// TestOwnMountHelper is the service of TestKilledServiceNeverLeavesItsMount. It
// does what the service avoids: it keeps reading through its own mount.
func TestOwnMountHelper(t *testing.T) {
	mountPoint := os.Getenv(ownMountHelper)
	if mountPoint == "" {
		t.Skip("only runs as a child process")
	}
	if os.Getenv(ignoreInterrupt) != "" {
		go func() {
			for ProbeMount(mountPoint) != nil {
				time.Sleep(20 * time.Millisecond)
			}
			// The latest handler is asked first, and this one says that it took
			// care of it, so neither Go nor WinFsp hears of it. WinFsp may add
			// its own only after the mount is there, so this one is added on.
			handler := windows.NewCallback(func(uint32) uintptr { return 1 })
			for round := 0; ; round++ {
				_, _, _ = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler").Call(handler, 1)
				if round == 20 {
					_ = os.WriteFile(os.Getenv(ignoreInterrupt), nil, 0o600)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()
	}
	for range 4 {
		go func() {
			for {
				// The folder must not be open before it is mounted.
				if _, err := os.ReadFile(filepath.Join(mountPoint, mountid.Path)); err == nil {
					_, _ = os.ReadDir(mountPoint)
				}
			}
		}()
	}
	t.Fatal(mountfs.Mount(context.Background(), mountfs.HostOptions{MountPoint: mountPoint, Filesystem: mountfs.New()}))
}

// A service that does not end when asked is killed. Its mount may then keep it
// from going away, and nobody else would remove that mount.
func TestStoppedServiceNeverLeavesItsMount(t *testing.T) {
	if os.Getenv("CODEXFOLD_RUN_WINFSP_TEST") == "" {
		t.Skip("set CODEXFOLD_RUN_WINFSP_TEST=1 to mount with WinFsp")
	}
	previous := windowsStopTimeout
	windowsStopTimeout = time.Second
	defer func() { windowsStopTimeout = previous }()
	for range 4 {
		root := t.TempDir()
		mountPoint := filepath.Join(root, "mount")
		if err := os.Mkdir(mountPoint, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(ownMountHelper, mountPoint)
		ignores := filepath.Join(root, "ignores")
		t.Setenv(ignoreInterrupt, ignores)
		log, err := os.Create(filepath.Join(root, "log"))
		if err != nil {
			t.Fatal(err)
		}
		stop, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(ignores); err == nil {
					break
				}
			}
			_ = windows.SetEvent(stop)
		}()
		started := time.Now()
		stopped, err := superviseOnce(WindowsDefinition{Program: os.Args[0], Arguments: []string{"-test.run=^TestOwnMountHelper$"}}, stop, log, log, t.Logf)
		_, _ = windows.CloseHandle(stop), log.Close()
		if !stopped || err == nil || !strings.Contains(err.Error(), "did not stop in time") || strings.Contains(err.Error(), "still there") {
			t.Fatalf("stopped = %t, %v", stopped, err)
		}
		if err := ProbeMount(mountPoint); err == nil {
			t.Fatal("the mount is still there")
		}
		t.Logf("gone after %s", time.Since(started).Round(10*time.Millisecond))
	}
}

func TestKilledServiceNeverLeavesItsMount(t *testing.T) {
	if os.Getenv("CODEXFOLD_RUN_WINFSP_TEST") == "" {
		t.Skip("set CODEXFOLD_RUN_WINFSP_TEST=1 to mount with WinFsp")
	}
	stuck := 0
	for range 6 {
		mountPoint := filepath.Join(t.TempDir(), "mount")
		if err := os.Mkdir(mountPoint, 0o700); err != nil {
			t.Fatal(err)
		}
		command := exec.Command(os.Args[0], "-test.run=^TestOwnMountHelper$")
		command.Env = append(os.Environ(), ownMountHelper+"="+mountPoint)
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.ReadFile(filepath.Join(mountPoint, mountid.Path)); err == nil {
				break
			}
			if time.Now().After(deadline) {
				_ = command.Process.Kill()
				t.Fatal("the mount did not appear")
			}
		}
		time.Sleep(200 * time.Millisecond)
		if err := command.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		ended := make(chan struct{})
		go func() {
			defer close(ended)
			_ = waitProcess(command, func(format string, values ...any) {
				stuck++
				t.Logf(format, values...)
			})
		}()
		select {
		case <-ended:
		case <-time.After(10 * time.Second):
			t.Fatal("the killed service did not go away")
		}
	}
	t.Logf("released %d of 6", stuck)
}

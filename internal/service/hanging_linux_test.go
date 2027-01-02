package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestProcessProgressStandsStillOnlyWhileAProcessDoesNotRun(t *testing.T) {
	// It gives up the processor again and again and uses hardly any time.
	napping := exec.Command("sh", "-c", "while :; do sleep 0.01; done")
	// It never gives up the processor by itself.
	busy := exec.Command("sh", "-c", "while :; do :; done")
	for _, command := range []*exec.Cmd{napping, busy} {
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
		pid := command.Process.Pid
		changes := func() bool {
			before := ProcessProgress(pid)
			if before == "" {
				t.Fatal("the system does not say")
			}
			time.Sleep(500 * time.Millisecond)
			return ProcessProgress(pid) != before
		}
		if !changes() {
			t.Errorf("%q works, and there is no progress", command.Args)
		}
		if err := unix.Kill(pid, unix.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
		if changes() {
			t.Errorf("%q was stopped, and there is progress", command.Args)
		}
	}
}

// What is not known must not look like a process that stands still.
func TestProcessProgressIsEmptyWhenTheSystemDoesNotSay(t *testing.T) {
	folder := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(folder, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const stat = "7 (a) b) S 1 7 7 0 -1 4194560 0 0 0 0 31 17 0 0 20 0 1 0 5\n"
	write("stat", stat)
	write("task/7/status", "Name:\tcodexfold\n")
	if got := processProgress(folder); got != "" {
		t.Errorf("without the switches: %q", got)
	}
	write("task/7/status", "Name:\tcodexfold\nvoluntary_ctxt_switches:\t5\nnonvoluntary_ctxt_switches:\t2\n")
	if got, want := processProgress(folder), "voluntary_ctxt_switches:\t5\nnonvoluntary_ctxt_switches:\t2\n31 17"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	write("stat", "")
	if got := processProgress(folder); got != "" {
		t.Errorf("without the processor time: %q", got)
	}
}

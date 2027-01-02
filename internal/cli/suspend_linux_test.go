package cli

import (
	"testing"

	"golang.org/x/sys/unix"
)

func suspendProcess(t *testing.T, pid int) {
	t.Helper()
	if err := unix.Kill(pid, unix.SIGSTOP); err != nil {
		t.Fatal(err)
	}
}

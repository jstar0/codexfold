package cli

import (
	"os"
	"strconv"
	"testing"
)

// Without systemd nothing would start the next service, and a program that only
// inherited its variables must not be taken for the service.
func TestOnlyAServiceOfSystemdIsWatched(t *testing.T) {
	us, parent := strconv.Itoa(os.Getpid()), strconv.Itoa(os.Getppid())
	for _, test := range []struct {
		socket, started string
		want            bool
	}{
		{"", "", false},
		{"", us, false},
		{"/run/user/1000/systemd/notify", us, true},
		{"/run/user/1000/systemd/notify", "", true},
		{"/run/user/1000/systemd/notify", parent, false},
	} {
		t.Setenv("NOTIFY_SOCKET", test.socket)
		t.Setenv("SYSTEMD_EXEC_PID", test.started)
		if got := startedBySystemd(); got != test.want {
			t.Errorf("socket %q, started %q: got %t", test.socket, test.started, got)
		}
	}
}

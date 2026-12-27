package cli

import (
	"runtime"
	"testing"
)

// needsMount skips tests of the mount, its service and the sessions they hold.
func needsMount(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no mount")
	}
}

package pack

import (
	"runtime"
	"testing"
)

// needsMount skips tests of deleting a session through the mount.
func needsMount(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no mount")
	}
}

// needsManifestCache skips tests that count how often manifests are read.
func needsManifestCache(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("without a file change time every manifest is read again")
	}
}

package storage

import (
	"runtime"
	"testing"
)

// needsManifestCache skips tests that count how often manifests are read.
func needsManifestCache(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("without a file change time every manifest is read again")
	}
}

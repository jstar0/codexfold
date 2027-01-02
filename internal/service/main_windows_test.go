package service

import (
	"os"
	"testing"
)

// The supervisor asks the mount with the program of the service. In these tests
// that is the test itself, which must not run all of them again.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "fs" {
		os.Exit(0)
	}
	os.Exit(m.Run())
}

package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// CanEndHanging says whether a service that hangs is ended here. On macOS its
// supervisor does that.
const CanEndHanging = true

// ProcessProgress changes whenever process pid runs, even for a moment. It is
// empty when the system does not say.
func ProcessProgress(pid int) string {
	// How long each thread has run and waited for a processor, and how often.
	threads, _ := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/schedstat", pid))
	var progress strings.Builder
	for _, thread := range threads {
		value, err := os.ReadFile(thread)
		if err != nil {
			continue // The thread has just ended, which is progress too.
		}
		progress.Write(value)
	}
	return progress.String()
}

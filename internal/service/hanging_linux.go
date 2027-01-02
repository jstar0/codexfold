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

// ProcessProgress changes when process pid runs. It is empty when the system does
// not say.
func ProcessProgress(pid int) string { return processProgress(fmt.Sprintf("/proc/%d", pid)) }

// processProgress uses what every kernel counts: how often each thread gave up
// the processor, and the processor time for one that never does. schedstat would
// be more exact, but some kernels have the file and leave it at zero.
func processProgress(folder string) string {
	var progress strings.Builder
	threads, _ := filepath.Glob(filepath.Join(folder, "task", "*", "status"))
	for _, thread := range threads {
		// One that is missing has just ended, which is progress too.
		status, _ := os.ReadFile(thread)
		for line := range strings.Lines(string(status)) {
			if strings.Contains(line, "ctxt_switches:") {
				progress.WriteString(line)
			}
		}
	}
	if progress.Len() == 0 {
		return ""
	}
	// The name of the program stands in brackets and may hold anything. utime
	// and stime are the 12th and 13th field after it.
	stat, _ := os.ReadFile(filepath.Join(folder, "stat"))
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(fields) < 13 {
		return ""
	}
	return progress.String() + fields[11] + " " + fields[12]
}

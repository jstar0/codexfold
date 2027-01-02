package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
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
	stat := processorTicks(folder)
	if stat == nil {
		return ""
	}
	return progress.String() + stat[0] + " " + stat[1]
}

// ProcessTransferred is how many bytes process pid has read and written, from
// wherever, if the system says.
func ProcessTransferred(pid int) (bytes uint64, known bool) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/io", pid))
	if err != nil {
		return 0, false
	}
	for line := range strings.Lines(string(data)) {
		name, value, _ := strings.Cut(line, ":")
		if name == "rchar" || name == "wchar" {
			count, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
			if err != nil {
				return 0, false
			}
			bytes, known = bytes+count, true
		}
	}
	return bytes, known
}

// ProcessorTime is how much processor time process pid has used, as far as the
// system says.
func ProcessorTime(pid int) time.Duration {
	var ticks int64
	for _, field := range processorTicks(fmt.Sprintf("/proc/%d", pid)) {
		value, _ := strconv.ParseInt(field, 10, 64)
		ticks += value
	}
	return time.Duration(ticks) * time.Second / 100 // The same on every processor we build for.
}

// processorTicks returns utime and stime. The name of the program stands in
// brackets and may hold anything. They are the 12th and 13th field after it.
func processorTicks(folder string) []string {
	stat, _ := os.ReadFile(filepath.Join(folder, "stat"))
	fields := strings.Fields(string(stat[strings.LastIndexByte(string(stat), ')')+1:]))
	if len(fields) < 13 {
		return nil
	}
	return fields[11:13]
}

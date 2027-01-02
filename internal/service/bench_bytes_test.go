//go:build linux

package service

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// What a helper that only waits reads and writes, every half second.
func TestBenchBytes(t *testing.T) {
	folder := t.TempDir()
	command := exec.Command(os.Args[0], "-test.run=^TestHelperServiceThatWaitsInItsStart$")
	command.Env = append(os.Environ(), "CODEXFOLD_TEST_WAITS="+folder)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = command.Process.Kill(); _ = command.Wait() }()
	for {
		if _, err := os.Stat(filepath.Join(folder, "ready")); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	read := func() (v [4]int) {
		data, _ := os.ReadFile(fmt.Sprintf("/proc/%d/io", command.Process.Pid))
		fmt.Sscanf(string(data), "rchar: %d\nwchar: %d\nsyscr: %d\nsyscw: %d", &v[0], &v[1], &v[2], &v[3])
		return
	}
	last, begun := read(), time.Now()
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		now := read()
		rate := float64(now[0]-last[0]+now[1]-last[1]) / time.Since(begun).Seconds()
		fmt.Printf("BENCH read %d B in %d calls, written %d B in %d calls, %.0f B/s\n", now[0]-last[0], now[2]-last[2], now[1]-last[1], now[3]-last[3], rate)
		last, begun = now, time.Now()
	}
}

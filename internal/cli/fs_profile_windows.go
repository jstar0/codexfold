//go:build windows

package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/pprof"
	"time"
)

// Only in this disposable diagnostic build, profile the service during the
// generated replacement workload. Report the busiest interval on the runner.
func startDiagnosticProfiles(ctx context.Context, _ string, out io.Writer) {
	dir := os.Getenv("PACE_PROFILE")
	if dir == "" || os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		return
	}
	go func() {
		flag := filepath.Join(dir, "ready")
		for {
			if _, err := os.Stat(flag); err == nil {
				break
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
		for i := 0; i < 24; i++ {
			if _, err := os.Stat(flag); err != nil {
				return
			}
			name := filepath.Join(dir, fmt.Sprintf("cpu-%02d.pprof", i))
			f, err := os.Create(name)
			if err != nil {
				fmt.Fprintln(out, err)
				return
			}
			if err := pprof.StartCPUProfile(f); err != nil {
				fmt.Fprintln(out, err)
				f.Close()
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(30 * time.Second):
			}
			pprof.StopCPUProfile()
			f.Close()
			fmt.Fprintln(out, "PROFILE finished", i)
			if ctx.Err() != nil {
				return
			}
		}
	}()
}

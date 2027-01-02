package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/jstar0/codexfold/internal/service"
	"github.com/spf13/cobra"
)

// startServiceWatch starts a small process that ends this one when it hangs.
// systemd starts a service again that ended, and cannot see one that hangs.
// Without systemd nothing would start the next one, so there is no watch.
func startServiceWatch(ctx context.Context, event io.Writer, store, mount string, limit time.Duration) {
	if !startedBySystemd() {
		return
	}
	go func() {
		for ctx.Err() == nil {
			err := runServiceWatch(store, mount, limit)
			if ctx.Err() != nil {
				return
			}
			_, _ = fmt.Fprintf(event, "the watch over this service ended and is started again in a minute: %v\n", err)
			select {
			case <-ctx.Done():
			case <-time.After(time.Minute):
			}
		}
	}()
}

// startedBySystemd is not true for a program that only inherited the variables of
// one that systemd started. Before version 248, systemd does not say which one it
// started.
func startedBySystemd() bool {
	started := os.Getenv("SYSTEMD_EXEC_PID")
	return os.Getenv("NOTIFY_SOCKET") != "" && (started == "" || started == strconv.Itoa(os.Getpid()))
}

func runServiceWatch(store, mount string, limit time.Duration) error {
	program, err := os.Executable()
	if err != nil {
		return err
	}
	command := exec.Command(program, "fs", "watch-service", "--store", store, "--mount", mount, "--silence-limit", limit.String())
	// It writes to the log itself, also while this process hangs. Its input ends
	// when this process does.
	command.Stderr = os.Stderr
	alive, err := command.StdinPipe()
	if err != nil {
		return err
	}
	defer alive.Close()
	if err := command.Start(); err != nil {
		return err
	}
	if err := command.Wait(); err != nil {
		return err
	}
	return errors.New("it ended by itself")
}

func addFSWatchServiceCommand(parent *cobra.Command) {
	var store, mount string
	var limit time.Duration
	command := &cobra.Command{
		Use: "watch-service", Hidden: true,
		Short: "End the service that started this command when it hangs",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if !filepath.IsAbs(store) || !filepath.IsAbs(mount) {
				return errors.New("absolute store and mount paths are required")
			}
			ctx, cancel := context.WithCancel(command.Context())
			defer cancel()
			pid := os.Getppid()
			go func() {
				_, _ = io.Copy(io.Discard, os.Stdin)
				cancel()
			}()
			log := newTimestampedWriter(command.ErrOrStderr())
			watch := &service.HangingWatch{
				Limit:       limit,
				Mounted:     func() (bool, error) { return service.MountPresent(mount) },
				Ask:         func() (<-chan bool, func(), error) { return mountid.AskService(mount) },
				Transferred: func() (uint64, bool) { return service.ProcessTransferred(pid) },
				Processor:   func() time.Duration { return service.ProcessorTime(pid) },
				OpenFile:    func() (string, error) { return service.OpenFileInMount(mount) },
				End:         func() error { return service.EndHanging(filepath.Join(store, "fs", "service.lock"), pid) },
				RecordPath:  filepath.Join(store, "fs", "service-hangs.json"),
				Event:       func(text string) { _, _ = fmt.Fprintf(log, "watch: %s\n", text) },
			}
			debug.FreeOSMemory() // It needs hardly any from now on, for as long as the service runs.
			watch.Run(ctx)
			return nil
		},
	}
	command.Flags().StringVar(&store, "store", "", "Fold store directory")
	command.Flags().StringVar(&mount, "mount", "", "Mounted CodexFold filesystem path")
	command.Flags().DurationVar(&limit, "silence-limit", 0, "How long the service may hang")
	parent.AddCommand(command)
}

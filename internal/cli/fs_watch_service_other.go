//go:build !linux

package cli

import (
	"context"
	"io"
	"time"

	"github.com/spf13/cobra"
)

// startServiceWatch does nothing here: the supervisor is another process.
func startServiceWatch(context.Context, io.Writer, string, string, time.Duration) {}

func addFSWatchServiceCommand(*cobra.Command) {}

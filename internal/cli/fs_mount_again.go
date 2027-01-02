package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/jstar0/codexfold/internal/mountfs"
)

const (
	// A new process may help where trying again does not, for example after WinFsp
	// was installed. It reads the whole store first, so the next ones try longer.
	mountAttemptsAtFirst = 6
	mountAttemptsLater   = 30
	// A mount that is there this long has come up.
	mountLasts = 10 * time.Second
	// What an older record says is over. Somebody who turns CodexFold on again
	// must not wait for all the later attempts.
	mountRecordLasts = 10 * time.Minute
)

// mountKeeper mounts again when that failed or when the mount went away. The
// service keeps what it has read from the store.
type mountKeeper struct {
	// mount calls ready when the files can be used, and returns when the mount is
	// gone.
	mount func(ctx context.Context, ready func()) error
	// gone is called after each attempt, before the next one.
	gone func()
	// recordPath is there from the time a process gave up until a mount has lasted.
	recordPath string
	event      func(string)
}

func (k *mountKeeper) run(ctx context.Context) error {
	allowed := mountAttemptsAtFirst
	if k.gaveUpBefore() {
		allowed = mountAttemptsLater
	}
	said := ""
	for failures := 0; ; {
		var lasted atomic.Bool
		var timer *time.Timer
		err := k.mount(ctx, func() {
			timer = time.AfterFunc(mountLasts, func() {
				lasted.Store(true)
				_ = os.Remove(k.recordPath)
			})
		})
		if timer != nil {
			timer.Stop()
		}
		if err == nil || ctx.Err() != nil || errors.Is(err, mountfs.ErrNeedsNewProcess) {
			return err
		}
		if lasted.Load() {
			failures, said, allowed = 0, "", mountAttemptsAtFirst
		}
		if failures++; failures >= allowed {
			if recordErr := k.remember(); recordErr != nil {
				k.event(fmt.Sprintf("remember that the mount did not come up: %v", recordErr))
			}
			return fmt.Errorf("the mount did not come up in %d attempts, a new process tries next: %w", failures, err)
		}
		if text := err.Error(); text != said {
			said = text
			k.event(fmt.Sprintf("there is no mount, and the service tries again until there is one: %v", err))
		}
		k.gone()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(mountPause(failures)):
		}
	}
}

// mountPause is 1, 2, 4, 8 and then 10 seconds.
func mountPause(failures int) time.Duration {
	return min(time.Second<<min(failures-1, 4), 10*time.Second)
}

type mountRecord struct {
	Last time.Time `json:"last"`
}

// gaveUpBefore reports whether the process before this one gave up.
func (k *mountKeeper) gaveUpBefore() bool {
	var record mountRecord
	data, err := os.ReadFile(k.recordPath)
	if err != nil || json.Unmarshal(data, &record) != nil {
		return false
	}
	since := time.Since(record.Last)
	return since >= 0 && since < mountRecordLasts
}

func (k *mountKeeper) remember() error {
	data, err := json.Marshal(mountRecord{time.Now().UTC()})
	if err != nil {
		return err
	}
	return os.WriteFile(k.recordPath, append(data, '\n'), 0o600)
}

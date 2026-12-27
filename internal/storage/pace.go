package storage

import (
	"context"
	"time"
)

// maxRest keeps one slow step from holding the next one back for long.
const maxRest = time.Second

// Rest waits as long as the step before it took. Long clean-ups that nobody
// waits for do this between two files, so that together they never keep a
// whole core busy. It returns early when ctx ends.
func Rest(ctx context.Context, worked time.Duration) {
	timer := time.NewTimer(min(max(worked, 0), maxRest))
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

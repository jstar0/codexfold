package fold

import (
	"context"
	"runtime"
	"sync"
)

// SeveralAtOnce calls work for every item that feed hands out, several at a
// time, and returns the first error. Half of the processors stay free, so a long
// check does not slow down whatever else the computer does.
func SeveralAtOnce[T any](ctx context.Context, feed func(hand func(T) error) error, work func(context.Context, T) error) error {
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	items := make(chan T)
	var workers sync.WaitGroup
	for range max(1, min(8, runtime.GOMAXPROCS(0)/2)) {
		workers.Go(func() {
			for item := range items {
				err := context.Cause(ctx)
				if err == nil {
					err = work(ctx, item)
				}
				if err != nil {
					stop(err)
					return
				}
			}
		})
	}
	err := feed(func(item T) error {
		select {
		case items <- item:
			return nil
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	})
	close(items)
	workers.Wait()
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jstar0/codexfold/internal/mountfs"
)

// keeping runs a mountKeeper in a world where waiting takes no time. mounts says for
// each attempt how long the mount lasts, and zero means that it does not come up.
// After the last one the mount stays.
type keeping struct {
	attempts []time.Duration // when each one began
	gone     int
	events   []string
	err      error
}

func keep(t *testing.T, record string, duration time.Duration, mounts ...time.Duration) *keeping {
	k := &keeping{}
	begun := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), duration)
	defer cancel()
	keeper := &mountKeeper{
		mount: func(ctx context.Context, ready func()) error {
			number := len(k.attempts)
			k.attempts = append(k.attempts, time.Since(begun))
			if number >= len(mounts) {
				ready()
				<-ctx.Done()
				return nil
			}
			if mounts[number] == 0 {
				return errors.New("no mount today")
			}
			ready()
			time.Sleep(mounts[number])
			return errors.New("it was taken away")
		},
		gone:       func() { k.gone++ },
		recordPath: record,
		event:      func(text string) { k.events = append(k.events, text) },
	}
	k.err = keeper.run(ctx)
	return k
}

func seconds(values ...int) (times []time.Duration) {
	for _, value := range values {
		times = append(times, time.Duration(value)*time.Second)
	}
	return times
}

func TestAMountThatFailsIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := keep(t, filepath.Join(t.TempDir(), "record"), time.Hour, 0, 0, 0)
		if k.err != nil || !slices.Equal(k.attempts, seconds(0, 1, 3, 7)) || k.gone != 3 {
			t.Errorf("%v, attempts at %v, %d times gone", k.err, k.attempts, k.gone)
		}
		if len(k.events) != 1 || !strings.Contains(k.events[0], "no mount today") {
			t.Errorf("said %q", k.events)
		}
	})
}

func TestAMountThatWasTakenAwayComesBackEachTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		k := keep(t, filepath.Join(t.TempDir(), "record"), 24*time.Hour, slices.Repeat(seconds(60), 50)...)
		if k.err != nil || len(k.attempts) != 51 || k.attempts[50] != 50*61*time.Second {
			t.Errorf("%v, attempts at %v", k.err, k.attempts)
		}
	})
}

// A new process gets its turn, and the ones after it try for longer.
func TestANewProcessTriesWhenTheMountStaysAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		record := filepath.Join(t.TempDir(), "record")
		never := slices.Repeat(seconds(0), 100)
		first := keep(t, record, time.Hour, never...)
		if first.err == nil || !slices.Equal(first.attempts, seconds(0, 1, 3, 7, 15, 25)) {
			t.Errorf("%v, attempts at %v", first.err, first.attempts)
		}
		for range 2 {
			if next := keep(t, record, time.Hour, never...); next.err == nil || len(next.attempts) != 30 {
				t.Errorf("%v, %d attempts", next.err, len(next.attempts))
			}
		}
		// It comes up, and only briefly. That changes nothing.
		if next := keep(t, record, time.Hour, append(seconds(1), never...)...); len(next.attempts) != 30 {
			t.Errorf("after a mount for a second: %d attempts", len(next.attempts))
		}
		if last := keep(t, record, time.Minute); last.err != nil {
			t.Error(last.err)
		}
		if again := keep(t, record, time.Hour, never...); len(again.attempts) != 6 {
			t.Errorf("after a mount that lasted: %d attempts", len(again.attempts))
		}
		// Whoever turns it on again later does not wait for all the attempts.
		time.Sleep(mountRecordLasts)
		if later := keep(t, record, time.Hour, never...); len(later.attempts) != 6 {
			t.Errorf("a while later: %d attempts", len(later.attempts))
		}
	})
}

func TestAProcessThatMustNotMountAgainEnds(t *testing.T) {
	attempts := 0
	keeper := &mountKeeper{mount: func(context.Context, func()) error {
		attempts++
		return fmt.Errorf("%w: the mount ended while it was starting", mountfs.ErrNeedsNewProcess)
	}}
	if err := keeper.run(t.Context()); !errors.Is(err, mountfs.ErrNeedsNewProcess) || attempts != 1 {
		t.Errorf("%v after %d attempts", err, attempts)
	}
}

func TestTheServiceStopsWhileItWaitsForTheMount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		if k := keep(t, filepath.Join(t.TempDir(), "record"), 10*time.Second, slices.Repeat(seconds(0), 100)...); k.err != nil {
			t.Error(k.err)
		}
	})
}

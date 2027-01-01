package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// brokenMount records what the supervisor does about it, and when.
type brokenMount struct {
	started time.Time
	done    []string

	mounted  bool
	mountErr func() error // nil mounts
	backend  func() error
	lookup   func() error
	release  func() error
	remedied func(string)
}

func (b *brokenMount) note(what string) {
	b.done = append(b.done, fmt.Sprintf("%s %s", time.Since(b.started).Round(time.Second), what))
	if b.remedied != nil {
		b.remedied(what)
	}
}

func (b *brokenMount) DaemonHealthy(context.Context, string) error { return b.backend() }
func (b *brokenMount) MountState(context.Context, string, time.Duration) (NativeFSKitMountState, error) {
	return NativeFSKitMountState{Mounted: b.mounted, Owned: b.mounted, Healthy: b.mounted}, nil
}

func (b *brokenMount) Mount(context.Context, string, string) error {
	if err := b.mountErr(); err != nil {
		b.note("failed")
		return err
	}
	b.note("mounted")
	b.mounted = true
	return nil
}

func (b *brokenMount) Unmount(context.Context, string, bool) error {
	b.note("unexpected unmount")
	return nil
}

func (b *brokenMount) Release(context.Context, string) error {
	b.note("release")
	err := b.release()
	b.mounted = err != nil
	return err
}

func (b *brokenMount) SelectExtension(_ context.Context, again bool) error {
	if again {
		b.note("register")
	} else {
		b.note("select")
	}
	return nil
}

func (b *brokenMount) StopExtensions(context.Context) error { b.note("stop extensions"); return nil }
func (b *brokenMount) RestartBackend(context.Context) error { b.note("restart backend"); return nil }
func (b *brokenMount) Lookup(context.Context, string) error { return b.lookup() }

func works() error { return nil }

func superviseBrokenMount(t *testing.T, b *brokenMount, span time.Duration) []string {
	t.Helper()
	b.started = time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), span)
	defer cancel()
	if err := RunNativeFSKitSupervisor(ctx, NativeFSKitSupervisorOptions{
		ResourcePath: absolute("/tmp/resource"), MountPoint: absolute("/tmp/mount"), Operations: b, Repairs: b,
	}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
	return b.done
}

func TestMountThatFailsGetsStrongerRemediesAndSlowerAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{backend: works, lookup: works, mountErr: func() error { return errors.New("unheard of") }}
		done := superviseBrokenMount(t, b, 10*time.Minute)
		want := []string{
			"0s select", "0s failed", "1s failed", "2s failed",
			"3s register", "3s failed", "4s failed", "5s failed",
			"6s stop extensions", "6s register", "6s failed",
			"8s failed", "12s failed", "20s failed", "30s failed", "40s failed",
		}
		if !slices.Equal(done[:len(want)], want) {
			t.Fatalf("%s", strings.Join(done[:len(want)], "\n"))
		}
		stops, attempts := 0, 0
		for _, entry := range done {
			if strings.HasSuffix(entry, "stop extensions") {
				stops++
			} else if strings.HasSuffix(entry, "failed") {
				attempts++
			}
		}
		if stops != 3 || attempts > 70 {
			t.Fatalf("%d restarts of the extension and %d attempts in ten minutes", stops, attempts)
		}
	})
}

func TestMountComesBackAfterTheRemedyThatHelps(t *testing.T) {
	for remedy, limit := range map[string]time.Duration{"select": 0, "register": 3 * time.Second, "stop extensions": 6 * time.Second} {
		synctest.Test(t, func(t *testing.T) {
			helped := false
			b := &brokenMount{backend: works, lookup: works, mountErr: func() error {
				if helped {
					return nil
				}
				return errors.New("unheard of")
			}, remedied: func(what string) { helped = helped || what == remedy }}
			done := superviseBrokenMount(t, b, time.Minute)
			if last := done[len(done)-1]; last != limit.String()+" mounted" {
				t.Fatalf("%s: %q", remedy, done)
			}
		})
	}
}

func TestBackendThatHangsIsRestartedAndOneThatAnswersIsNot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		restarted := time.Time{}
		b := &brokenMount{mounted: true, lookup: works}
		b.backend = func() error {
			if !restarted.IsZero() {
				return nil
			}
			return context.DeadlineExceeded
		}
		b.remedied = func(what string) { restarted = time.Now() }
		if done := superviseBrokenMount(t, b, 20*time.Minute); !slices.Equal(done, []string{"3m0s restart backend"}) {
			t.Fatalf("%q", done)
		}
	})
	synctest.Test(t, func(t *testing.T) {
		rounds := 0
		b := &brokenMount{mounted: true, lookup: works, backend: func() error {
			// An overloaded computer: one answer in fifty.
			if rounds++; rounds%50 == 0 {
				return nil
			}
			return context.DeadlineExceeded
		}}
		if done := superviseBrokenMount(t, b, 20*time.Minute); len(done) != 0 {
			t.Fatalf("%q", done)
		}
	})
}

func TestMountThatDoesNotAnswerIsMadeAgain(t *testing.T) {
	broken := errors.New("protocol error")
	synctest.Test(t, func(t *testing.T) {
		again := false
		b := &brokenMount{mounted: true, backend: works, release: works, mountErr: works, remedied: func(what string) { again = again || what == "mounted" }}
		b.lookup = func() error {
			if time.Since(b.started) < 30*time.Second || again {
				return nil
			}
			return broken
		}
		done := superviseBrokenMount(t, b, 20*time.Minute)
		if want := []string{"2m0s restart backend", "5m0s release", "5m0s select", "5m0s mounted"}; !slices.Equal(done, want) {
			t.Fatalf("%q", done)
		}
	})
	// A program has a file open.
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, backend: works, lookup: func() error { return broken }, release: func() error { return errors.New("busy") }, mountErr: works}
		done := superviseBrokenMount(t, b, 20*time.Minute)
		if want := []string{"1m0s restart backend", "4m0s release", "10m0s release"}; !slices.Equal(done, want) {
			t.Fatalf("%q", done)
		}
	})
	// One slow answer is no reason for anything.
	synctest.Test(t, func(t *testing.T) {
		rounds := 0
		b := &brokenMount{mounted: true, backend: works, lookup: func() error {
			if rounds++; rounds%3 == 0 {
				return nil
			}
			return context.DeadlineExceeded
		}}
		if done := superviseBrokenMount(t, b, 20*time.Minute); len(done) != 0 {
			t.Fatalf("%q", done)
		}
	})
}

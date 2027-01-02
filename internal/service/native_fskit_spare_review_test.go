package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jstar0/codexfold/internal/fskitstatus"
)

// awayFor adds up how long there was no mount at all.
type awayFor struct {
	*brokenMount
	since time.Time
	total time.Duration
	times int
}

func (a *awayFor) Unmount(ctx context.Context, p string, f bool) error {
	err := a.brokenMount.Unmount(ctx, p, f)
	if err == nil {
		a.since, a.times = time.Now(), a.times+1
	}
	return err
}
func (a *awayFor) MountSpare(ctx context.Context, p string) error {
	err := a.brokenMount.MountSpare(ctx, p)
	if err == nil && !a.since.IsZero() {
		a.total += time.Since(a.since)
		a.since = time.Time{}
	}
	return err
}

func (a *awayFor) Mount(ctx context.Context, r, p string) error {
	done := make(chan error, 1)
	go func() { done <- a.brokenMount.Mount(ctx, r, p) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func supervise(t *testing.T, resource string, ops NativeFSKitOperations, repairs NativeFSKitRepairs, status string, span time.Duration) {
	ctx, cancel := context.WithTimeout(t.Context(), span)
	defer cancel()
	if err := RunNativeFSKitSupervisor(ctx, NativeFSKitSupervisorOptions{ResourcePath: resource, MountPoint: absolute("/tmp/mount"), Operations: ops, Repairs: repairs, StatusPath: status}); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func TestTheSessionsAreNotTakenAwayEveryMinute(t *testing.T) {
	for name, slow := range map[string]time.Duration{"refused at once": 0, "hangs": time.Minute} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := &brokenMount{mounted: true, spare: true, backend: works, lookup: works, spareErr: works, extensionErr: works, started: time.Now(),
					mountErr: func() error { time.Sleep(slow); return errors.New("only in the other folder") }}
				a := &awayFor{brokenMount: b}
				supervise(t, t.TempDir(), a, a, "", time.Hour)
				time.Sleep(time.Hour)
				t.Logf("taken away %d times in an hour, without a mount for %s", a.times, a.total)
				if a.times > 7 {
					t.Error("not less and less often")
				}
			})
		})
	}
}

func TestTheExtensionIsTriedAgainBeforeAnOldTryCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broken := false
		b := &brokenMount{mounted: true, spare: true, backend: works, lookup: works, spareErr: works, started: time.Now()}
		b.extensionErr = func() error {
			if broken {
				return errors.New("broken again")
			}
			return nil
		}
		b.mountErr = func() error {
			if broken {
				time.Sleep(time.Minute)
			}
			return b.extensionErr()
		}
		b.busy = func() bool { return time.Since(b.started) < 3*time.Hour }
		time.AfterFunc(10*time.Minute, func() { broken = true })
		a := &awayFor{brokenMount: b}
		supervise(t, t.TempDir(), a, a, "", 3*time.Hour+5*time.Minute)
		time.Sleep(time.Hour)
		t.Logf("%s\nwithout a mount for %s", strings.Join(b.done, "\n"), a.total)
		if a.times != 0 {
			t.Error("taken away on what was true three hours ago")
		}
	})
}

// tested keeps the second mount, and answers nothing once ctx is over, like a command.
type tested struct {
	*brokenMount
	there bool
	stop  func()
}

func (m *tested) MountState(ctx context.Context, folder string, d time.Duration) (NativeFSKitMountState, error) {
	if err := ctx.Err(); err != nil {
		return NativeFSKitMountState{}, err
	}
	if folder != absolute("/tmp/mount") {
		return NativeFSKitMountState{Mounted: m.there, Owned: m.there, Healthy: m.there}, nil
	}
	return m.brokenMount.MountState(ctx, folder, d)
}
func (m *tested) MountReadOnly(ctx context.Context, folder string) error {
	m.there = true
	m.stop()
	return ctx.Err()
}
func (m *tested) Release(ctx context.Context, folder string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	m.there = false
	return nil
}

func TestNothingStaysMountedWhenTheSupervisorStopsDuringATry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &tested{brokenMount: &brokenMount{mounted: true, spare: true, backend: works, lookup: works, spareErr: works, started: time.Now()}}
		ctx, cancel := context.WithCancel(t.Context())
		m.stop = cancel
		if err := RunNativeFSKitSupervisor(ctx, NativeFSKitSupervisorOptions{ResourcePath: t.TempDir(), MountPoint: absolute("/tmp/mount"), Operations: m, Repairs: m}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if m.there {
			t.Error("the second mount is left behind")
		}
	})
}

func TestSinceWhenSurvivesARestartBeforeItIsHealthy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		since := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC).Format(time.RFC3339Nano)
		down := true
		b := &brokenMount{mounted: true, spare: true, lookup: works, spareErr: works, extensionErr: works, mountErr: works, started: time.Now(),
			status: filepath.Join(t.TempDir(), "status", "supervisor.json"),
			backend: func() error {
				if down {
					return errors.New("starting")
				}
				return nil
			}}
		if err := fskitstatus.Write(b.status, fskitstatus.Snapshot{Component: "supervisor", State: "healthy", SpareSince: since, SpareReason: "before"}); err != nil {
			t.Fatal(err)
		}
		resource := t.TempDir()
		supervise(t, resource, b, b, b.status, 5*time.Second)
		down = false
		supervise(t, resource, b, b, b.status, 5*time.Second)
		if got, err := fskitstatus.Read(b.status); err != nil || got.SpareSince != since || got.SpareReason != "before" {
			t.Errorf("since %q because %q, %v", got.SpareSince, got.SpareReason, err)
		}
	})
}

// oneCopy stays on the list of macOS, whatever is done about it.
type oneCopy struct{ *brokenMount }

func (o oneCopy) SelectExtension(ctx context.Context, again bool) error {
	_ = o.brokenMount.SelectExtension(ctx, again)
	return errors.New("one old copy of the App cannot be taken off the list")
}

func TestACopyThatStaysOnTheListDoesNotKeepTheExtensionAway(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, spare: true, backend: works, lookup: works, spareErr: works, extensionErr: works, mountErr: works, started: time.Now()}
		supervise(t, t.TempDir(), b, oneCopy{b}, "", 12*time.Hour)
		if b.spare {
			t.Errorf("still without the extension after 12 hours, tried %t", strings.Contains(strings.Join(b.done, "\n"), "tried"))
		}
	})
	synctest.Test(t, func(t *testing.T) { // the usual way goes on
		b := &brokenMount{backend: works, lookup: works, spareErr: works, extensionErr: works, mountErr: works, started: time.Now()}
		supervise(t, t.TempDir(), b, oneCopy{b}, "", time.Minute)
		if !b.mounted || b.spare {
			t.Error("not mounted through the extension")
		}
	})
}

func TestASlowServiceAfterTheSpareMountCostsNoSecondBreak(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{lookup: works, spareErr: works, started: time.Now()}
		var spareAt time.Time
		fixed := false
		b.mountErr = func() error {
			if !fixed {
				return errors.New("broken")
			}
			return nil
		}
		b.extensionErr = b.mountErr
		b.remedied = func(what string) {
			if what == "spare" && spareAt.IsZero() {
				spareAt = time.Now()
				fixed = true
			}
		}
		b.backend = func() error {
			if !spareAt.IsZero() && time.Since(spareAt) < 20*time.Second {
				return errors.New("starting")
			}
			return nil
		}
		supervise(t, t.TempDir(), b, b, "", 10*time.Minute)
		log := strings.Join(b.done, "\n")
		if strings.Count(log, " unmounted") != 1 {
			t.Error(log[strings.Index(log, "spare")-6:])
		}
	})
}

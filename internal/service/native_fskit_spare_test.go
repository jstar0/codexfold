package service

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jstar0/codexfold/internal/fskitstatus"
)

// awayFor adds up how long there was no mount at all.
type awayFor struct {
	*brokenMount
	hangs func() bool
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

// Mount may hang, and ends with its context like a command.
func (a *awayFor) Mount(ctx context.Context, resource, folder string) error {
	if a.hangs != nil && a.hangs() {
		<-ctx.Done()
		return ctx.Err()
	}
	return a.brokenMount.Mount(ctx, resource, folder)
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
	for name, hangs := range map[string]bool{"refused at once": false, "hangs": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				a := &awayFor{hangs: func() bool { return hangs }, brokenMount: &brokenMount{
					mounted: true, spare: true, backend: works, lookup: works, spareErr: works, extensionErr: works, started: time.Now(),
					mountErr: func() error { return errors.New("only in the other folder") },
				}}
				supervise(t, t.TempDir(), a, a, "", time.Hour)
				if a.times > 7 || a.total > 7*time.Minute {
					t.Errorf("taken away %d times in an hour, without a mount for %s", a.times, a.total)
				}
			})
		})
	}
}

func TestTheExtensionIsTriedAgainBeforeAnOldTryCounts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, spare: true, backend: works, lookup: works, spareErr: works, mountErr: works, started: time.Now()}
		broken := func() bool { return time.Since(b.started) > 10*time.Minute }
		b.extensionErr = func() error {
			if broken() {
				return errors.New("broken again")
			}
			return nil
		}
		b.busy = func() bool { return time.Since(b.started) < 3*time.Hour }
		a := &awayFor{brokenMount: b, hangs: broken}
		supervise(t, t.TempDir(), a, a, "", 3*time.Hour+5*time.Minute)
		if a.times != 0 {
			t.Errorf("taken away on what was true three hours ago:\n%s", strings.Join(b.done, "\n"))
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

// A mount that macOS makes through the extension and that never answers.
func TestASilentExtensionLeavesOnlyTheSpareWay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, backend: works, release: works, mountErr: works, spareErr: works,
			extensionErr: func() error { return errors.New("no answer") }, status: filepath.Join(t.TempDir(), "status", "supervisor.json")}
		b.lookup = func() error {
			if b.spare {
				return nil
			}
			return errors.New("no answer")
		}
		done := superviseBrokenMount(t, b, 6*time.Minute)
		want := []string{"1m0s restart backend", "4m0s release", "4m0s select", "4m0s mounted", "5m0s release", "5m0s spare"}
		if len(done) < len(want) || !slices.Equal(done[:len(want)], want) {
			t.Errorf("%q", done)
		}
		if got, err := fskitstatus.Read(b.status); err != nil || got.SpareReason != "the mount does not answer: no answer" {
			t.Errorf("%+v, %v", got, err)
		}
	})
	// It answers in the other folder only. The breaks grow, and nobody waits for
	// the other remedies again.
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, spare: true, backend: works, release: works, mountErr: works, spareErr: works, extensionErr: works, started: time.Now()}
		b.lookup = func() error {
			if b.spare {
				return nil
			}
			return errors.New("no answer")
		}
		a := &awayFor{brokenMount: b}
		supervise(t, t.TempDir(), a, a, "", 12*time.Hour)
		if !b.spare || a.times > 24 {
			t.Errorf("spare %t, taken away %d times in 12 hours", b.spare, a.times)
		}
	})
}

// Each new mount answers for a moment and then no more.
func TestAnExtensionThatHangsAgainAndAgainIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, backend: works, release: works, mountErr: works, spareErr: works, extensionErr: works}
		mountedAt := time.Now()
		b.remedied = func(what string) {
			if what == "mounted" {
				mountedAt = time.Now()
			}
		}
		b.lookup = func() error {
			if b.spare || time.Since(mountedAt) < 30*time.Second {
				return nil
			}
			return errors.New("no answer")
		}
		a := &awayFor{brokenMount: b}
		b.started = time.Now()
		supervise(t, t.TempDir(), a, a, "", 12*time.Hour)
		first := slices.IndexFunc(b.done, func(what string) bool { return strings.HasSuffix(what, " spare") })
		if first < 0 || !slices.Contains([]string{"6m", "7m", "8m"}, b.done[first][:2]) {
			t.Errorf("%q", b.done[:min(len(b.done), 12)])
		}
		if !b.spare || a.times > 30 {
			t.Errorf("spare %t, taken away %d times in 12 hours", b.spare, a.times)
		}
	})
}

// After ten minutes of answers everything before is forgotten.
func TestAnExtensionThatProvedItselfStartsAnew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, backend: works, release: works, mountErr: works, spareErr: works, extensionErr: works}
		begun := time.Now()
		b.lookup = func() error {
			if since := time.Since(begun); since < 5*time.Minute || since > 30*time.Minute && since < 35*time.Minute {
				return errors.New("no answer")
			}
			return nil
		}
		for _, what := range superviseBrokenMount(t, b, time.Hour) {
			if strings.HasSuffix(what, " spare") {
				t.Errorf("%q", b.done)
			}
		}
	})
}

func TestMountsThatHangDoNotTakeTenMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{backend: works, lookup: works, spareErr: works, extensionErr: func() error { return errors.New("no") }, started: time.Now()}
		a := &awayFor{brokenMount: b, hangs: func() bool { return true }}
		supervise(t, t.TempDir(), a, a, "", 4*time.Minute)
		if want := []string{"0s select", "1m1s register", "2m2s stop extensions", "2m2s register", "3m10s spare"}; !slices.Equal(b.done, want) {
			t.Errorf("%q", b.done)
		}
	})
}

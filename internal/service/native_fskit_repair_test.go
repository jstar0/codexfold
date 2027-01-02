package service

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

	"github.com/jstar0/codexfold/internal/fskitstatus"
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

	spare        bool         // the mount is the spare one
	spareErr     func() error // nil mounts; without it there is no spare way
	extensionErr func() error // of the try in another folder
	busy         func() bool  // a program uses the mount
	status       string
}

func (b *brokenMount) note(what string) {
	b.done = append(b.done, fmt.Sprintf("%s %s", time.Since(b.started).Round(time.Second), what))
	if b.remedied != nil {
		b.remedied(what)
	}
}

func (b *brokenMount) DaemonHealthy(context.Context, string) error { return b.backend() }
func (b *brokenMount) MountState(_ context.Context, folder string, _ time.Duration) (NativeFSKitMountState, error) {
	if folder != absolute("/tmp/mount") {
		return NativeFSKitMountState{}, nil
	}
	return NativeFSKitMountState{Mounted: b.mounted, Owned: b.mounted, Healthy: b.mounted, Spare: b.spare}, nil
}

func (b *brokenMount) MountSpare(context.Context, string) error {
	if b.spareErr == nil {
		return errors.ErrUnsupported
	}
	if err := b.spareErr(); err != nil {
		b.note("spare failed")
		return err
	}
	b.note("spare")
	b.mounted, b.spare = true, true
	return nil
}

func (b *brokenMount) MountReadOnly(context.Context, string) error {
	err := b.extensionErr()
	if err != nil {
		b.note("tried in vain")
	} else {
		b.note("tried")
	}
	return err
}

func (b *brokenMount) Mount(context.Context, string, string) error {
	if err := b.mountErr(); err != nil {
		b.note("failed")
		return err
	}
	b.note("mounted")
	b.mounted, b.spare = true, false
	return nil
}

func (b *brokenMount) Unmount(context.Context, string, bool) error {
	if b.busy != nil && b.busy() {
		return errors.New("resource busy")
	}
	b.note("unmounted")
	b.mounted = false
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
		ResourcePath: t.TempDir(), MountPoint: absolute("/tmp/mount"), Operations: b, Repairs: b, StatusPath: b.status,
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
		b := &brokenMount{mounted: true, backend: works, lookup: func() error { return broken }, release: func() error { return errors.New("busy") }, mountErr: works,
			status: filepath.Join(t.TempDir(), "status", "supervisor.json")}
		for when, want := range map[time.Duration]string{30 * time.Second: "healthy", 65 * time.Second: "recovering", 15 * time.Minute: "recovering"} {
			time.AfterFunc(when, func() {
				if snapshot, err := fskitstatus.Read(b.status); err != nil || snapshot.State != want || strings.Contains(snapshot.Detail, broken.Error()) != (want == "recovering") {
					t.Errorf("after %s: %+v, %v", when, snapshot, err)
				}
			})
		}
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

func TestWithoutTheExtensionOnlyAfterEveryRemedyAndOnlyWhileItFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		broken := true
		b := &brokenMount{backend: works, lookup: works, spareErr: works, status: filepath.Join(t.TempDir(), "status", "supervisor.json")}
		fails := func() error {
			if broken {
				return errors.New("unheard of")
			}
			return nil
		}
		// macOS 26 refuses right after the extension was registered.
		registered := time.Now()
		b.remedied = func(what string) {
			if what == "register" {
				registered = time.Now()
			}
		}
		b.mountErr, b.extensionErr = fails, func() error {
			if time.Since(registered) < 2*time.Second {
				return errors.New("unheard of")
			}
			return fails()
		}
		b.busy = func() bool { return time.Since(b.started) < 40*time.Minute }
		time.AfterFunc(20*time.Minute, func() { broken = false })

		status := func(when time.Duration, want string) {
			time.AfterFunc(when, func() {
				if snapshot, err := fskitstatus.Read(b.status); err != nil || snapshot.State != "healthy" || snapshot.SpareReason != want || (snapshot.SpareSince != "") != (want != "") {
					t.Errorf("after %s: %+v, %v", when, snapshot, err)
				}
			})
		}
		status(90*time.Second+time.Millisecond, "mount native FSKit volume: unheard of")
		status(3*time.Minute+time.Millisecond, "unheard of") // from the last try
		status(39*time.Minute+time.Millisecond, "unheard of")
		status(42*time.Minute+time.Millisecond, "")

		done := superviseBrokenMount(t, b, time.Hour)
		var attempts int
		for attempts = 0; !strings.HasSuffix(done[attempts], " spare"); attempts++ {
		}
		if done[attempts] != "1m0s spare" || !slices.Contains(done[:attempts], "6s stop extensions") {
			t.Fatalf("%s", strings.Join(done[:attempts+1], "\n"))
		}
		try := func(at time.Duration, results ...string) []string {
			did := []string{at.String() + " stop extensions", at.String() + " register"}
			for n, result := range results {
				did = append(did, (at+time.Duration(n)*time.Second).String()+" "+result)
			}
			return did
		}
		var want []string
		at := 2 * time.Minute
		for n := range 4 {
			want = append(want, try(at, "tried in vain", "tried in vain", "tried in vain", "tried in vain")...)
			at += 3*time.Second + 2*time.Minute<<n
		}
		want = append(want, try(at, "tried in vain", "tried in vain", "tried")...)
		want = append(want, "40m14s unmounted", "40m14s select", "40m14s mounted")
		if !slices.Equal(done[attempts+1:], want) {
			t.Fatalf("%s", strings.Join(done[attempts+1:], "\n"))
		}
	})
}

func TestBackWithoutTheExtensionAtOnceIfItFailsAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &brokenMount{mounted: true, spare: true, backend: works, lookup: works, spareErr: works,
			extensionErr: works, mountErr: func() error { return errors.New("only in the other folder") }}
		done := superviseBrokenMount(t, b, 90*time.Second)
		if want := []string{"1m0s stop extensions", "1m0s register", "1m0s tried", "1m0s unmounted", "1m0s select", "1m0s failed", "1m1s spare"}; !slices.Equal(done, want) {
			t.Fatalf("%q", done)
		}
	})
}

func TestASpareMountIsTakenOverAndOneThatIsGoneIsNot(t *testing.T) {
	since := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, there := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			b := &brokenMount{mounted: there, spare: there, backend: works, lookup: works, spareErr: works,
				extensionErr: func() error { return errors.New("no") }, mountErr: func() error { return errors.New("no") },
				status: filepath.Join(t.TempDir(), "status", "supervisor.json")}
			if err := fskitstatus.Write(b.status, fskitstatus.Snapshot{
				Component: "supervisor", State: "healthy", SpareSince: since.Format(time.RFC3339Nano), SpareReason: "before",
			}); err != nil {
				t.Fatal(err)
			}
			done := superviseBrokenMount(t, b, 30*time.Second)
			snapshot, err := fskitstatus.Read(b.status)
			if err != nil {
				t.Fatal(err)
			}
			if there && (len(done) != 0 || snapshot.SpareSince != since.Format(time.RFC3339Nano) || snapshot.SpareReason != "before") {
				t.Fatalf("%q, %+v", done, snapshot)
			}
			// After the Mac was started again, the extension gets every chance first.
			if !there && (snapshot.SpareSince != "" || slices.Contains(done, "1s spare")) {
				t.Fatalf("%q, %+v", done, snapshot)
			}
		})
	}
}

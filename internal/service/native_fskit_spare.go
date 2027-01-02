package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	// The sessions are mounted without the extension after this many attempts and
	// this much time, when every remedy was used and the last one had its chance.
	// A multiple of the attempts before the first remedy.
	mountAttemptsBeforeSpare = 9
	timeBeforeSpare          = time.Minute
	// Whether the extension works again is tried after 1, 2, 4, 8, 16 and then
	// every 30 minutes.
	slowestExtensionTry = 30 * time.Minute
	// A try that went well is repeated after this time, because a program may keep
	// a file open for hours.
	extensionTryCounts = 10 * time.Minute
)

// nativeFSKitSpare is the last resort: the sessions are mounted without the
// extension. The mount is meant to go through the extension, so this is reported
// for as long as it lasts, and the supervisor goes back as soon as it can.
type nativeFSKitSpare struct {
	use *SpareUse // nil while the extension is in use
	// before is what the supervisor before this one reported, until this one has
	// seen whether that mount is still there.
	before *SpareUse
	// used is set from the first use until the extension has proved itself. The
	// sessions then do not wait for all the remedies a second time.
	used bool
	// silent is why the sessions are mounted this way although macOS does mount
	// them through the extension.
	silent error

	tries   int // since the extension last proved itself
	nextTry time.Time
	worked  time.Time // the last try went well, and only a program in the mount is in the way
}

// wait puts the next try off, each time for longer.
func (s *nativeFSKitSpare) wait() {
	s.worked = time.Time{}
	s.nextTry = time.Now().Add(min(time.Minute<<min(s.tries, 10), slowestExtensionTry))
	s.tries++
}

// see takes note of what is mounted. It may be older than this process.
func (r *nativeFSKitRepairer) see(state NativeFSKitMountState) {
	before := r.spare.before
	r.spare.before = nil
	switch {
	case !state.Owned:
	case !state.Spare:
		r.spare.use = nil
	default:
		// The service may have been too slow when this mount was made.
		_ = r.mounted(nil)
		if r.spare.use != nil {
			return
		}
		r.useSpare("")
		if before != nil {
			r.spare.use = before
		}
	}
}

func (r *nativeFSKitRepairer) useSpare(reason string) {
	tries := 0
	if r.spare.used {
		tries = r.spare.tries // it worked in the other folder only
	}
	r.spare = nativeFSKitSpare{use: &SpareUse{Since: time.Now(), Reason: reason}, used: true, tries: tries}
	// What was done for the other mount says nothing about this one.
	r.answersSince, r.patience, r.remediesDone, r.madeAgain = time.Time{}, 0, 0, false
	r.spare.wait()
}

// mountSpare mounts without the extension if it is time to, and returns whether it did.
func (r *nativeFSKitRepairer) mountSpare(ctx context.Context) bool {
	due := r.mountFailures >= mountAttemptsBeforeSpare && time.Since(r.firstFailure) >= timeBeforeSpare
	if !due && !(r.spare.used && r.mountFailures != 0) && r.spare.silent == nil {
		return false
	}
	reason := r.spare.silent
	if reason == nil {
		reason = r.mountErr
	}
	mounted := false
	r.try(ctx, "mount without the extension, which cannot be started", func(ctx context.Context) error {
		err := r.repairs.MountSpare(ctx, r.mountPoint)
		mounted = err == nil
		return err
	})
	if mounted {
		r.useSpare(reason.Error())
	}
	return mounted
}

// leaveSpare takes the spare mount away when the extension works again and no
// program uses the mount. It returns true if the mount has to be made again.
func (r *nativeFSKitRepairer) leaveSpare(ctx context.Context) bool {
	if r.spare.use == nil || time.Now().Before(r.spare.nextTry) {
		return false
	}
	if time.Since(r.spare.worked) >= extensionTryCounts {
		if err := r.tryExtension(ctx); err != nil {
			if ctx.Err() != nil {
				return false
			}
			r.spare.wait()
			r.spare.use = &SpareUse{Since: r.spare.use.Since, Reason: err.Error()}
			if r.event != nil {
				r.event(fmt.Sprintf("the extension still does not work: %v", err))
			}
			return false
		}
		first := r.spare.worked.IsZero()
		r.spare.worked = time.Now()
		if first && r.event != nil {
			r.event("the extension works again and is used once no program has a file open")
		}
	}
	unmountCtx, cancel := context.WithTimeout(ctx, mountCommandTimeout)
	defer cancel()
	// Without force, macOS refuses while a program uses the mount.
	if err := r.operations.Unmount(unmountCtx, r.mountPoint, false); err != nil {
		r.spare.nextTry = time.Now().Add(time.Minute)
		return false
	}
	return true
}

// ExtensionTestFolder is where a supervisor tries whether the extension works.
func ExtensionTestFolder(resourcePath string) string {
	return filepath.Join(resourcePath, "extension-test")
}

// clearTest takes the second mount away. It has its own time, because it is
// needed most when the try has used up all of it or the supervisor is stopped.
func (r *nativeFSKitRepairer) clearTest(ctx context.Context) error {
	folder := ExtensionTestFolder(r.resourcePath)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), repairTimeout)
	defer cancel()
	state, err := r.operations.MountState(ctx, folder, selectionTimeout)
	if err == nil && state.Mounted {
		err = r.repairs.Release(ctx, folder)
	}
	if err == nil {
		_ = os.Remove(folder) // only the empty folder, never what may be mounted
	}
	return err
}

// tryExtension mounts through the extension in a folder that nobody uses, after
// the strongest remedy for it. The sessions stay available meanwhile, and nothing
// can be changed through that second mount.
func (r *nativeFSKitRepairer) tryExtension(ctx context.Context) (err error) {
	folder := ExtensionTestFolder(r.resourcePath)
	ctx, cancel := context.WithTimeout(ctx, 3*mountCommandTimeout)
	defer cancel()
	if err := r.clearTest(ctx); err != nil { // the last one may have been left behind
		return err
	}
	// As before every mount, a remedy that fails does not decide. The mount does.
	if err := errors.Join(r.repairs.StopExtensions(ctx), r.repairs.SelectExtension(ctx, true)); err != nil && r.event != nil {
		r.event(fmt.Sprintf("before the extension is tried: %v", err))
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, r.clearTest(ctx)) }()
	// macOS 26 refuses for a moment after the extension was registered.
	for attempt := range 4 {
		if attempt != 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(r.interval):
			}
		}
		mountCtx, cancelMount := context.WithTimeout(ctx, mountCommandTimeout)
		err = r.repairs.MountReadOnly(mountCtx, folder)
		cancelMount()
		if err == nil {
			break
		}
	}
	if err != nil {
		return err
	}
	lookupCtx, cancelLookup := context.WithTimeout(ctx, r.limit/9)
	defer cancelLookup()
	return r.repairs.Lookup(lookupCtx, folder)
}

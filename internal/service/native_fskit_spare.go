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
	mountAttemptsBeforeSpare = 9
	timeBeforeSpare          = time.Minute
	// Whether the extension works again is tried after 1, 2, 4, 8, 16 and then
	// every 30 minutes.
	slowestExtensionTry = 30 * time.Minute
)

// nativeFSKitSpare is the last resort: the sessions are mounted without the
// extension. The mount is meant to go through the extension, so this is reported
// for as long as it lasts, and the supervisor goes back as soon as it can.
type nativeFSKitSpare struct {
	use *SpareUse // nil while the extension is in use
	// before is what the supervisor before this one reported. It counts only if
	// that mount is still there.
	before *SpareUse
	// used is set from the first use until the extension has proved itself. The
	// sessions then do not wait for all the remedies a second time.
	used bool

	tries   int
	nextTry time.Time
	works   bool // the extension does, and only a program in the mount is in the way
}

// see takes note of what is mounted. It may be older than this process.
func (r *nativeFSKitRepairer) see(state NativeFSKitMountState) {
	switch {
	case !state.Owned:
	case !state.Spare:
		r.spare.use = nil
	case r.spare.use == nil:
		before := r.spare.before
		r.useSpare("")
		if before != nil {
			r.spare.use = before
		}
	}
}

func (r *nativeFSKitRepairer) useSpare(reason string) {
	r.spare = nativeFSKitSpare{use: &SpareUse{Since: time.Now(), Reason: reason}, used: true, nextTry: time.Now().Add(time.Minute)}
}

// mountSpare mounts without the extension if it is time to, and returns whether it did.
func (r *nativeFSKitRepairer) mountSpare(ctx context.Context) bool {
	due := r.mountFailures >= mountAttemptsBeforeSpare && time.Since(r.firstFailure) >= timeBeforeSpare
	if !due && !(r.spare.used && r.mountFailures != 0) {
		return false
	}
	reason := r.mountErr.Error()
	mounted := false
	r.try(ctx, "mount without the extension, which cannot be started", func(ctx context.Context) error {
		err := r.repairs.MountSpare(ctx, r.mountPoint)
		mounted = err == nil
		return err
	})
	if mounted {
		r.useSpare(reason)
	}
	return mounted
}

// leaveSpare takes the spare mount away when the extension works again and no
// program uses the mount. It returns true if the mount has to be made again.
func (r *nativeFSKitRepairer) leaveSpare(ctx context.Context) bool {
	if r.spare.use == nil || time.Now().Before(r.spare.nextTry) {
		return false
	}
	if !r.spare.works {
		if err := r.tryExtension(ctx); err != nil {
			if ctx.Err() != nil {
				return false
			}
			r.spare.nextTry = time.Now().Add(min(time.Minute<<min(r.spare.tries, 10), slowestExtensionTry))
			r.spare.tries++
			r.spare.use = &SpareUse{Since: r.spare.use.Since, Reason: err.Error()}
			if r.event != nil {
				r.event(fmt.Sprintf("the extension still does not work: %v", err))
			}
			return false
		}
		r.spare.works = true
		if r.event != nil {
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

// tryExtension mounts through the extension in a folder that nobody uses, after
// the strongest remedy for it. The sessions stay available meanwhile, and nothing
// can be changed through that second mount.
func (r *nativeFSKitRepairer) tryExtension(ctx context.Context) (err error) {
	folder := filepath.Join(r.resourcePath, "extension-test")
	ctx, cancel := context.WithTimeout(ctx, 3*mountCommandTimeout)
	defer cancel()
	clear := func() error {
		state, err := r.operations.MountState(ctx, folder, selectionTimeout)
		if err != nil || !state.Mounted {
			return err
		}
		return r.repairs.Release(ctx, folder)
	}
	if err := clear(); err != nil { // the last one may have been left behind
		return err
	}
	if err := errors.Join(r.repairs.StopExtensions(ctx), r.repairs.SelectExtension(ctx, true)); err != nil {
		return err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, clear())
		_ = os.Remove(folder) // only the empty folder, never what may be mounted
	}()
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

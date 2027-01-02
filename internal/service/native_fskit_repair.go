package service

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// NativeFSKitRepairs are the remedies for a mount that stays away or does not
// answer. None of them touches a session file, and none takes a mount away
// while a program has a file open in it.
type NativeFSKitRepairs interface {
	// SelectExtension leaves the extension of the installed App as the only one
	// that macOS can start for a mount. With again it is also registered anew.
	SelectExtension(ctx context.Context, again bool) error
	// StopExtensions ends extension processes that serve no mount.
	StopExtensions(ctx context.Context) error
	// RestartBackend ends a backend that has its socket and does not answer.
	// launchd starts the next one, and the mount stays.
	RestartBackend(ctx context.Context) error
	// Lookup asks the mount for a name that does not exist.
	Lookup(ctx context.Context, mountPoint string) error
	// Release takes the mount away, unless a program has a file open in it.
	Release(ctx context.Context, mountPoint string) error
	// MountReadOnly mounts through the extension in a folder that is there.
	MountReadOnly(ctx context.Context, folder string) error
	// MountSpare mounts the sessions without the extension.
	MountSpare(ctx context.Context, mountPoint string) error
}

const (
	// Attempts to mount before each remedy, all multiples of the first. They follow
	// each other quickly, because most failures right after a login pass by themselves.
	mountAttemptsBeforeRegistration = 3
	mountAttemptsBeforeRestart      = 6
	// The strongest remedy is used again after this many attempts.
	mountAttemptsBetweenRestarts = 30 // also a multiple
	slowestMountAttempts         = 10 * time.Second
	mountCommandTimeout          = time.Minute
	selectionTimeout             = 10 * time.Second
	repairTimeout                = time.Minute
	DefaultSilenceLimit          = 3 * time.Minute
	// A mount that was repaired has to answer for this long. One that answers for a
	// moment and hangs again is no better than one that never answers.
	repairProved = 10 * time.Minute
)

// nativeFSKitFailure says which part failed. Its text is that of the error.
type nativeFSKitFailure struct {
	error
	backend  bool
	repeated bool // nothing was tried since the last report
	hung     bool // macOS did not say no, it said nothing
}

func (f *nativeFSKitFailure) Unwrap() error { return f.error }

// nativeFSKitRepairer goes from the mildest remedy to the strongest. It does
// not ask for the cause: the next one may be one that nobody has seen yet.
type nativeFSKitRepairer struct {
	repairs      NativeFSKitRepairs
	operations   NativeFSKitOperations
	resourcePath string
	mountPoint   string
	interval     time.Duration
	// limit is how long the backend or the mount may stay silent.
	limit time.Duration
	event func(string)

	mountFailures int
	firstFailure  time.Time
	nextMount     time.Time
	mountErr      error
	spare         nativeFSKitSpare

	backendDown      time.Time
	backendRestarted time.Time

	nextLookup   time.Time
	unanswered   time.Time
	lookupErr    error
	lastRemedy   time.Time
	patience     time.Duration // until the next remedy
	remediesDone int
	madeAgain    bool // and not proved since
	answersSince time.Time
}

func newNativeFSKitRepairer(options NativeFSKitSupervisorOptions, operations NativeFSKitOperations) *nativeFSKitRepairer {
	limit := options.SilenceLimit
	if limit <= 0 {
		limit = DefaultSilenceLimit
	}
	r := &nativeFSKitRepairer{
		repairs: options.Repairs, operations: operations, resourcePath: options.ResourcePath, mountPoint: options.MountPoint,
		interval: options.Interval, limit: limit, event: options.Event,
	}
	r.spare.before = options.spare
	return r
}

func (r *nativeFSKitRepairer) try(ctx context.Context, what string, remedy func(context.Context) error) {
	ctx, cancel := context.WithTimeout(ctx, repairTimeout)
	defer cancel()
	err := remedy(ctx)
	if r.event == nil {
		return
	}
	if err != nil {
		r.event(fmt.Sprintf("%s: %v", what, err))
		return
	}
	r.event(what)
}

// mount tries to mount when it is time to, after the remedy that is due.
func (r *nativeFSKitRepairer) mount(ctx context.Context) error {
	if now := time.Now(); now.Before(r.nextMount) {
		return &nativeFSKitFailure{error: r.mountErr, repeated: true}
	}
	if r.repairs != nil {
		if r.mountSpare(ctx) {
			return nil
		}
		switch restarts := r.mountFailures - mountAttemptsBeforeRestart; {
		case r.mountFailures == 0:
			// Before the first attempt, because an older copy of the App would
			// mount as well, with all its old faults.
			selectCtx, cancel := context.WithTimeout(ctx, selectionTimeout)
			if err := r.repairs.SelectExtension(selectCtx, false); err != nil && r.event != nil {
				r.event(fmt.Sprintf("look for other copies of the App: %v", err))
			}
			cancel()
		case r.mountFailures == mountAttemptsBeforeRegistration:
			r.try(ctx, "register the FSKit extension again", func(ctx context.Context) error { return r.repairs.SelectExtension(ctx, true) })
		case restarts >= 0 && restarts%mountAttemptsBetweenRestarts == 0:
			r.try(ctx, "restart the FSKit extension", func(ctx context.Context) error {
				// A test mount that was left behind would protect the extension.
				return errors.Join(r.clearTest(ctx), r.repairs.StopExtensions(ctx), r.repairs.SelectExtension(ctx, true))
			})
		}
	}
	mountCtx, cancel := context.WithTimeout(ctx, mountCommandTimeout)
	defer cancel()
	if err := r.operations.Mount(mountCtx, r.resourcePath, r.mountPoint); err != nil {
		return &nativeFSKitFailure{error: fmt.Errorf("mount native FSKit volume: %w", err), hung: mountCtx.Err() != nil}
	}
	r.spare.use, r.answersSince = nil, time.Time{}
	return nil
}

// mounted records how an attempt to mount ended.
func (r *nativeFSKitRepairer) mounted(err error) error {
	if err == nil {
		r.mountFailures, r.nextMount, r.mountErr = 0, time.Time{}, nil
		return nil
	}
	var failure *nativeFSKitFailure
	known := errors.As(err, &failure)
	if known && failure.repeated {
		return err
	}
	if r.mountFailures == 0 {
		r.firstFailure = time.Now()
	}
	r.mountFailures++
	if known && failure.hung {
		// It took a minute and is worth as much as the attempts up to the next remedy.
		for r.mountFailures%mountAttemptsBeforeRegistration != 0 {
			r.mountFailures++
		}
	}
	pause := r.interval
	for range r.mountFailures - mountAttemptsBeforeRestart {
		if pause *= 2; pause >= slowestMountAttempts {
			pause = slowestMountAttempts
			break
		}
	}
	r.nextMount, r.mountErr = time.Now().Add(pause), err
	return err
}

// observe looks at the outcome of a round, and returns true when the mount
// was taken away and has to be made again.
func (r *nativeFSKitRepairer) observe(ctx context.Context, err error) bool {
	if r.repairs == nil || ctx.Err() != nil {
		return false
	}
	now := time.Now()
	var failure *nativeFSKitFailure
	if errors.As(err, &failure) && failure.backend {
		if r.backendDown.IsZero() {
			r.backendDown = now
		}
		// A backend on an overloaded computer answers now and then, and the time
		// starts anew.
		if now.Sub(r.backendDown) >= r.limit && now.Sub(r.backendRestarted) >= r.limit {
			r.backendRestarted = now
			r.try(ctx, "restart the backend, which does not answer", r.repairs.RestartBackend)
		}
		return false
	}
	// Both the failure to mount and a slow mount table mean that it answered.
	if err == nil || failure != nil || errors.Is(err, ErrNativeFSKitMountProbeInconclusive) {
		r.backendDown = time.Time{}
	}
	return err == nil && (r.lookup(ctx) || r.leaveSpare(ctx))
}

// silent returns what is wrong with a mount that is there and has not worked for
// some time.
func (r *nativeFSKitRepairer) silent() error {
	if r.unanswered.IsZero() || time.Since(r.unanswered) < r.limit/3 {
		return nil
	}
	return r.lookupErr
}

// lookup finds a mount that is there and does not work, which neither the mount
// table nor the backend can tell.
func (r *nativeFSKitRepairer) lookup(ctx context.Context) bool {
	now := time.Now()
	if now.Before(r.nextLookup) {
		return false
	}
	lookupCtx, cancel := context.WithTimeout(ctx, r.limit/9)
	err := r.repairs.Lookup(lookupCtx, r.mountPoint)
	cancel()
	if err == nil {
		r.nextLookup = time.Now().Add(r.limit / 3)
		r.unanswered, r.spare.silent = time.Time{}, nil
		if r.answersSince.IsZero() {
			r.answersSince = now
		}
		if now.Sub(r.answersSince) >= repairProved {
			r.patience, r.remediesDone, r.madeAgain = 0, 0, false
			r.spare.used = r.spare.use != nil
		}
		return false
	}
	if ctx.Err() != nil {
		return false
	}
	r.answersSince = time.Time{}
	r.lookupErr = fmt.Errorf("the mount does not answer: %w", err)
	r.nextLookup = time.Now().Add(r.limit / 9)
	if r.unanswered.IsZero() {
		r.unanswered = now
	}
	if r.silent() == nil {
		return false
	}
	if now.Sub(r.lastRemedy) < r.patience {
		return false
	}
	// What did not help is used less and less often: 3, 6, 12, 24 and 48 minutes apart.
	r.lastRemedy, r.patience = now, r.limit<<min(r.remediesDone, 4)
	r.remediesDone++
	if r.event != nil {
		r.event(r.lookupErr.Error())
	}
	if r.remediesDone == 1 {
		// The extension connects again. Files that are open stay open.
		r.try(ctx, "restart the backend for a mount that does not answer", r.repairs.RestartBackend)
		return false
	}
	gone := false
	r.try(ctx, "take away a mount that does not answer", func(ctx context.Context) error {
		err := r.repairs.Release(ctx, r.mountPoint)
		gone = err == nil
		return err
	})
	switch {
	case !gone || r.spare.use != nil:
	case r.madeAgain || r.spare.used:
		// Another mount through the extension would be as silent as the last one.
		r.spare.silent = r.lookupErr
	default:
		r.madeAgain, r.patience = true, r.limit/3
	}
	return gone
}

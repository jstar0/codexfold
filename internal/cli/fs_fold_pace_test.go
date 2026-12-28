package cli

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/mountfs"
)

// A round hands over one file after another. Waiting for the daemon to look
// took longer than folding most files, and the size of the next round was
// worked out from that.
func TestFilesAreHandedOverWithoutWaiting(t *testing.T) {
	store := t.TempDir()
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(filepath.Join(store, "native"))
	if err := filesystem.SetManagedStore(store); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := startEnrollmentRequests(ctx, filesystem, t.TempDir(), store, io.Discard)
	t.Cleanup(func() { cancel(); <-done })
	const files = 12
	started := time.Now()
	for range files {
		id, err := newEnrollmentID()
		if err != nil {
			t.Fatal(err)
		}
		// There is no such file, so the answer comes at once.
		result, err := submitEnrollment(ctx, store, enrollmentRequest{ID: id, Route: "/sessions/none.jsonl"})
		if err != nil || !result.Rejected {
			t.Fatalf("answer = %+v, %v", result, err)
		}
	}
	if took := time.Since(started); took > files*time.Second/2 {
		t.Fatalf("handing over %d files took %v", files, took)
	}
}

func TestAFullRoundIsFollowedByTheNext(t *testing.T) {
	oldRunner, oldPoll, oldPause := runServiceEnrollmentCycle, enrollmentPolicyPollInterval, enrollmentBacklogMinPause
	t.Cleanup(func() {
		runServiceEnrollmentCycle, enrollmentPolicyPollInterval, enrollmentBacklogMinPause = oldRunner, oldPoll, oldPause
	})
	enrollmentPolicyPollInterval, enrollmentBacklogMinPause = time.Millisecond, time.Millisecond
	full := func() FSEnrollmentApplyResult {
		return FSEnrollmentApplyResult{
			Plan: enroll.Plan{Decisions: []enroll.Decision{
				{Eligible: true, Selected: true},
				{Reasons: []enroll.Reason{enroll.ReasonBatchLimit}},
			}},
			Apply: enroll.ApplyResult{Applied: 1},
		}
	}
	for _, test := range []struct {
		name   string
		change func(*FSEnrollmentApplyResult)
		batch  int
		err    error
		goesOn bool
	}{
		{name: "full round", goesOn: true},
		{name: "size chosen by the user", batch: 10},
		{name: "nothing left", change: func(r *FSEnrollmentApplyResult) { r.Plan.Decisions = r.Plan.Decisions[:1] }},
		{name: "the rest is not ready", change: func(r *FSEnrollmentApplyResult) {
			r.Plan.Decisions[1].Reasons = []enroll.Reason{enroll.ReasonStabilityPending}
		}},
		{name: "nothing could be folded", change: func(r *FSEnrollmentApplyResult) { r.Apply.Applied = 0 }},
		{name: "originals cannot be removed yet", change: func(r *FSEnrollmentApplyResult) { r.Maintenance.ReclaimDeferred = true }},
		{name: "the round failed", err: errors.New("no space")},
	} {
		t.Run(test.name, func(t *testing.T) {
			rounds := make(chan struct{}, 100)
			runServiceEnrollmentCycle = func(context.Context, enrollmentFlags, enrollmentApplyHooks) (FSEnrollmentApplyResult, error) {
				select {
				case rounds <- struct{}{}:
				default:
				}
				result := full()
				if test.change != nil {
					test.change(&result)
				}
				return result, test.err
			}
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go func() {
				runPeriodicEnrollment(ctx, enrollmentFlags{batchSize: test.batch}, time.Hour, nil)
				close(done)
			}()
			defer func() { cancel(); <-done }()
			<-rounds
			patience := 100 * time.Millisecond
			if test.goesOn {
				patience = 10 * time.Second
			}
			select {
			case <-rounds:
				if !test.goesOn {
					t.Fatal("the next round came before its time")
				}
			case <-time.After(patience):
				if test.goesOn {
					t.Fatal("the next round waits for the whole interval")
				}
			}
		})
	}
}

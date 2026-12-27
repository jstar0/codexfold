package cli

import (
	"context"
	"testing"
	"time"
)

func TestKnownSessionStatesAreReadAgainWhenSomethingChanged(t *testing.T) {
	g := newGatedMaintenance(t)
	known := knownStatesFor(g.store)
	known.gate.now = func() time.Time { return g.now }
	background := withBackgroundWork(context.Background())
	read := func(ctx context.Context, wantRead bool) error {
		t.Helper()
		before := g.passes
		states, err := enrollmentSessionStates(ctx, g.store, discoverEnrollmentSessionStates)
		if ran := g.passes != before; ran != wantRead {
			t.Fatalf("read the sessions: %t, want %t", ran, wantRead)
		}
		if err == nil && len(states) != 1 {
			t.Fatalf("%d sessions, want 1", len(states))
		}
		return err
	}
	g.age()
	for _, step := range []struct {
		ctx  context.Context
		read bool
	}{{background, true}, {background, false}, {context.Background(), true}, {background, false}} {
		if err := read(step.ctx, step.read); err != nil {
			t.Fatal(err)
		}
	}

	// Damage without any trace in the folders is found by the safety interval,
	// and is then reported by every check.
	damageSession(t, g)
	g.now = g.now.Add(managedReloadSafetyInterval)
	for range 2 {
		if err := read(background, true); err == nil {
			t.Fatal("a damaged session was not reported")
		}
	}
}

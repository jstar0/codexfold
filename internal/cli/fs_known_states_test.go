package cli

import (
	"context"
	"os"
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

func TestTheFirstPassReadsTheSessionsAgainOnlyWhenSomethingChanged(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, g *gatedMaintenance){
		"nothing": nil,
		"a published state": func(t *testing.T, g *gatedMaintenance) {
			if err := os.Rename(g.state, g.state+".new"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(g.state+".new", g.state); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGatedMaintenance(t)
			g.age()
			read, err := readSessionStates(g.store)
			if err != nil || len(read.states) != 1 {
				t.Fatalf("%d sessions, %v", len(read.states), err)
			}
			// What was read is recognizable, so it shows when it is used again.
			read.states[0].Generation = 99
			if change != nil {
				change(t, g)
			}
			states, issues, err := read.again(g.store)
			if err != nil || len(issues) != 0 || len(states) != 1 {
				t.Fatalf("%d sessions, %d issues, %v", len(states), len(issues), err)
			}
			if reused := states[0].Generation == 99; reused != (change == nil) {
				t.Fatalf("used the first reading: %t", reused)
			}
			if states, _, err := read.again(g.store); err != nil || states[0].Generation == 99 {
				t.Fatalf("used the first reading twice: %v", err)
			}
		})
	}
}

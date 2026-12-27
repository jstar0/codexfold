package cli

import (
	"os"
	"testing"
)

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

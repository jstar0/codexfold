package cli

import (
	"context"
	"path/filepath"
	"slices"
	"sync"

	"github.com/jstar0/codexfold/internal/vfs"
)

// knownSessionStates is the list of sessions one check of the service read, for
// the next step and the next check to use while nothing changed. Reading it
// means opening several files of every session. It follows the rules of
// managedReloadGate, so a list that could not be read completely is never kept
// and none is used for longer than the safety interval.
type knownSessionStates struct {
	mu     sync.Mutex
	gate   *managedReloadGate
	states []vfs.SessionState
}

var (
	knownStatesMu sync.Mutex
	knownStates   = map[string]*knownSessionStates{}
)

func knownStatesFor(store string) *knownSessionStates {
	knownStatesMu.Lock()
	defer knownStatesMu.Unlock()
	store = filepath.Clean(store)
	known := knownStates[store]
	if known == nil {
		known = &knownSessionStates{gate: newManagedReloadGate(managedReloadSafetyInterval)}
		knownStates[store] = known
	}
	return known
}

// enrollmentSessionStates lists the store's sessions with read. A command the user runs
// always reads them; the service's own checks may use what is known.
func enrollmentSessionStates(ctx context.Context, store string, read func(string) ([]vfs.SessionState, error)) ([]vfs.SessionState, error) {
	if !isBackgroundWork(ctx) {
		return read(store)
	}
	known := knownStatesFor(store)
	known.mu.Lock()
	defer known.mu.Unlock()
	startedAt := known.gate.now()
	fingerprint, fingerprintErr := managedReloadFingerprintOf(store, 0)
	if fingerprintErr == nil && known.gate.skip(fingerprint) {
		return slices.Clone(known.states), nil
	}
	states, err := read(store)
	known.gate.finish(fingerprint, startedAt, fingerprintErr == nil && err == nil)
	known.states = slices.Clone(states)
	return states, err
}

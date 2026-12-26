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

// sessionStatesRead is one reading of all sessions, with what the store looked
// like right before it.
type sessionStatesRead struct {
	states []vfs.SessionState
	issues []vfs.SessionStateIssue
	gate   *managedReloadGate
}

func readSessionStates(store string) (sessionStatesRead, error) {
	read := sessionStatesRead{gate: newManagedReloadGate(managedReloadLookInterval)}
	startedAt := read.gate.now()
	fingerprint, fingerprintErr := managedReloadFingerprintOf(store, 0)
	var err error
	read.states, read.issues, err = vfs.DiscoverSessionStatesDetailedReadOnly(store)
	read.gate.finish(fingerprint, startedAt, fingerprintErr == nil && err == nil && len(read.issues) == 0)
	return read, err
}

// again returns the same reading if the store still looks the same, and reads
// everything once more if not. It serves once: the next pass needs its own.
func (r *sessionStatesRead) again(store string) ([]vfs.SessionState, []vfs.SessionStateIssue, error) {
	gate := r.gate
	r.gate = nil
	if gate != nil {
		if fingerprint, err := managedReloadFingerprintOf(store, 0); err == nil && gate.skip(fingerprint) {
			return slices.Clone(r.states), nil, nil
		}
	}
	return vfs.DiscoverSessionStatesDetailedReadOnly(store)
}

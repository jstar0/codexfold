package cli

import (
	"slices"

	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/vfs"
)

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

// namesOfUnfinishedSessions reads the list of names if any session still has an
// original. The list holds every session, so it is read once for all of them. It
// only rules sessions out: a name that is taken away meanwhile belongs to a
// session that is finished with, and a session without a name is checked against
// the list as it is then.
func namesOfUnfinishedSessions(store string, states []vfs.SessionState) (mountfs.ManagedNamespaceSnapshot, error) {
	if !slices.ContainsFunc(states, func(state vfs.SessionState) bool { return state.NativeSnapshot.Path != "" }) {
		return mountfs.ManagedNamespaceSnapshot{}, nil
	}
	return mountfs.ManagedNamespaceSnapshotFromStore(store)
}

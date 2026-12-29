package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jstar0/codexfold/internal/storage"
)

// enrollmentMaintenanceSafetyInterval bounds how long the service trusts an
// unchanged store before it looks for space to reclaim anyway.
const enrollmentMaintenanceSafetyInterval = 6 * time.Hour

// maintenanceGate lets the service leave out a reclaiming pass, which reads
// every session's metadata several times, when the last one left nothing to do
// and nothing it reads has changed since. It follows the rules of
// managedReloadGate: a pass that failed or left work is never skipped after.
//
// It decides nothing about reading files back. The proof that stored bytes are
// intact is required before every change to the store, whatever this gate says.
type maintenanceGate struct {
	*managedReloadGate
	managed int
}

var (
	maintenanceGatesMu sync.Mutex
	maintenanceGates   = map[string]*maintenanceGate{}
)

func maintenanceGateFor(store string) *maintenanceGate {
	maintenanceGatesMu.Lock()
	defer maintenanceGatesMu.Unlock()
	store = filepath.Clean(store)
	gate := maintenanceGates[store]
	if gate == nil {
		gate = &maintenanceGate{managedReloadGate: newManagedReloadGate(enrollmentMaintenanceSafetyInterval)}
		maintenanceGates[store] = gate
	}
	return gate
}

// maintenanceFingerprintOf covers what a reclaiming pass reads: what the
// managed reload reads, the store's settings, loose objects, manifests below
// manifests/ and every file of every pack.
func maintenanceFingerprintOf(store string) (managedReloadFingerprint, error) {
	paths := []string{filepath.Join(store, storage.PolicyFilename)}
	for _, directory := range []string{"objects", "manifests", "packs"} {
		root := filepath.Join(store, directory)
		entries, err := os.ReadDir(root)
		if err != nil && !os.IsNotExist(err) {
			return managedReloadFingerprint{}, err
		}
		paths = append(paths, root)
		for _, entry := range entries {
			if !entry.IsDir() {
				continue // replaced by a rename, which its directory shows
			}
			path := filepath.Join(root, entry.Name())
			paths = append(paths, path)
			if directory != "packs" {
				continue
			}
			files, err := os.ReadDir(path)
			if err != nil {
				return managedReloadFingerprint{}, err
			}
			for _, file := range files {
				if !file.IsDir() { // leases/ changes whenever somebody reads
					paths = append(paths, filepath.Join(path, file.Name()))
				}
			}
		}
	}
	return managedReloadFingerprintOf(store, 0, paths...)
}

// packGenerationsWaiting reports whether an old pack is still there, because
// somebody reads from it or because the current one was not proven to replace
// it. Neither shows in the fingerprint when it ends.
func packGenerationsWaiting(store string) bool {
	entries, err := os.ReadDir(filepath.Join(store, "packs"))
	if err != nil {
		return !os.IsNotExist(err)
	}
	generations := 0
	for _, entry := range entries {
		if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
			generations++
		}
	}
	return generations > 1
}

// runGatedMaintenance is the service's reclaiming pass.
func runGatedMaintenance(ctx context.Context, home, store string, newlyApplied int, retireNative, needsPacking bool, progress func(int, int, int)) (FSEnrollmentMaintenanceResult, error) {
	gate := maintenanceGateFor(store)
	startedAt := gate.now()
	fingerprint, err := maintenanceFingerprintOf(store)
	if err == nil && newlyApplied == 0 && !needsPacking && retireNative && gate.skip(fingerprint) &&
		!packGenerationsWaiting(store) && !packWasteWorthCompacting(store) {
		retention, retentionErr := storage.LoadRetentionPolicy(store)
		if retentionErr == nil {
			progress(2, 2, gate.managed)
			return FSEnrollmentMaintenanceResult{NativeRetention: retention.NativeSnapshots}, nil
		}
	}
	managed := 0
	result, maintenanceErr := runEnrollmentMaintenanceWithProgress(ctx, home, store, newlyApplied, retireNative, needsPacking, func(done, total, count int) {
		managed = count
		progress(done, total, count)
	})
	gate.managed = managed
	gate.finish(fingerprint, startedAt, err == nil && maintenanceErr == nil && !result.ReclaimDeferred)
	return result, maintenanceErr
}

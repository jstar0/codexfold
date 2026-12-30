// Diagnostics for the disposable runner. Do not change the decision or retry
// the operation. The observer reads both generations and the retirement proof.
package vfs

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

type checkedPublication struct{ error }

func (e *checkedPublication) Unwrap() error { return e.error }

func checkPublication(path string, old, current SessionState, oldData []byte, kind string) error {
	if old.Generation == 0 || old.NativeSnapshot.Path == "" || current.Generation != old.Generation+1 ||
		current.NativeSnapshot != (NativeFile{}) {
		return errors.New("not the retirement of a retained original")
	}
	want := old
	want.Generation++
	want.NativeSnapshot = NativeFile{}
	if current != want {
		return errors.New("other fields changed")
	}
	original, err := encodeSessionState(old)
	if err != nil {
		return err
	}
	if oldData != nil && !bytes.Equal(original, oldData) {
		return errors.New("earlier state bytes differ")
	}
	dir := filepath.Dir(path)
	store := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	proof, err := LoadNativeRetirementProof(filepath.Join(dir, NativeRetirementFilename))
	if err != nil {
		return err
	}
	if proof.Snapshot != old.NativeSnapshot || proof.StateGeneration != old.Generation || proof.SessionID != old.SessionID {
		return errors.New("unrelated retirement proof")
	}
	primary, _, err := readSessionState(path)
	if err != nil {
		return err
	}
	if primary != current {
		return errors.New("primary did not converge on the new checkpoint")
	}
	if err := ValidateNativeRetirementProofForState(store, current, proof); err != nil {
		return err
	}
	chain, err := loadStateCheckpointChain(dir, current.SessionID, true)
	if err != nil {
		return err
	}
	if chain.checkpoint.State != current {
		return errors.New("published state moved again")
	}
	for _, cp := range chain.lineage {
		if cp.State == old && cp.StateSHA256 == digestStateBytes(original) {
			fmt.Fprintf(os.Stderr, "CONFIRMED kind=%s id=%s generation=%d->%d old=%s new=%s proof=verified primary=current\n",
				kind, old.SessionID, old.Generation, current.Generation, cp.StateSHA256, chain.catalog.StateSHA256)
			return nil
		}
	}
	return errors.New("missing previous state in verified checkpoint history")
}

func observeCheckpointDifference(path string, old SessionState, data []byte, published SessionState) error {
	cause := errors.New("primary session state differs from its published checkpoint")
	first := time.Now()
	captureObserved(path, first, "observed", data)
	time.Sleep(time.Second)
	again := time.Now()
	state, raw, stateErr := readSessionState(path)
	head, headErr := loadCatalogStateCheckpoint(filepath.Dir(path), old.SessionID)
	captureObserved(path, first, "after-1s", raw)
	agreed := stateErr == nil && headErr == nil && state == head.checkpoint.State && state == published &&
		digestStateBytes(raw) == head.catalog.StateSHA256 && head.checkpoint.StateSHA256 == head.catalog.StateSHA256
	fmt.Fprintf(os.Stderr, "SECOND id=%s first_ns=%d second_ns=%d agreed=%v primary_err=%v catalog_err=%v\n", old.SessionID, first.UnixNano(), again.UnixNano(), agreed, stateErr, headErr)
	if !agreed {
		fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=catalog did not match at one second\n", old.SessionID)
		return cause
	}
	if err := checkPublication(path, old, published, data, "catalog"); err != nil {
		fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=catalog err=%v\n", old.SessionID, err)
		return cause
	}
	return &checkedPublication{cause}
}

func observeOldSnapshotRequest(path string, current SessionState, snapshot NativeFile, restMatches bool) {
	if !restMatches || current.Generation == 0 {
		fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=request unexpected manifest or generation\n", current.SessionID)
		return
	}
	old := current
	old.Generation--
	old.NativeSnapshot = snapshot
	if err := checkPublication(path, old, current, nil, "request"); err != nil {
		fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=request err=%v\n", current.SessionID, err)
	}
}

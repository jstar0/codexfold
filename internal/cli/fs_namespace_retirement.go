package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

func startNamespaceRetirement(ctx context.Context, filesystem *mountfs.Filesystem, store string, control func() enroll.Control, diagnostics io.Writer) <-chan struct{} {
	done := make(chan struct{})
	stopped := func() bool { return !control().Enabled || restoreAllInProgress(store) }
	filesystem.SetReplacementFoldPacing(restAfterWork, stopped, func() time.Duration { return control().StableFor })
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		previous, previousCleanup := "", ""
		foldingWaits := false
		for second := 0; ; second++ {
			if second != 0 {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
			var err error
			look := second%10 == 0
			// While everything is restored, a person waits for the last record of
			// a replaced file to go. Each try may meet other work in the store.
			if look || filesystem.DeletionsWaiting() || restoreAllInProgress(store) {
				// A cleanup that cannot run yet (a file that changed and is
				// preserved) must not hold up the rest.
				if cleanupErr := filesystem.RetryNativeCleanups(); cleanupErr != nil && cleanupErr.Error() != previousCleanup {
					fmt.Fprintf(diagnostics, "native cleanup: %v\n", cleanupErr)
					previousCleanup = cleanupErr.Error()
				}
				err = filesystem.RetireReplacedFiles(ctx)
			} else if !foldingWaits {
				continue
			}
			// Every look reads the times of all files that wait to be folded.
			mayFold := look || foldingWaits
			foldingWaits = false
			if mayFold && err == nil && !stopped() {
				// The enrollment cycle works in the same store. Take turns with
				// it, or each stops the other again and again.
				if foldingWaits = !storeMaintenanceMu.TryLock(); !foldingWaits {
					err = filesystem.FoldNativeReplacements(ctx, func(ctx context.Context, source, id string) (*vfs.Session, io.Closer, error) {
						return prepareNamespaceReplacement(ctx, store, source, id)
					})
					storeMaintenanceMu.Unlock()
				}
			}
			if errors.Is(err, storage.ErrOperationLockHeld) || errors.Is(err, storage.ErrManagedSessionBusy) {
				err = nil
			}
			if err != nil && !errors.Is(err, context.Canceled) && err.Error() != previous {
				fmt.Fprintf(diagnostics, "replaced file cleanup: %v\n", err)
				previous = err.Error()
			}
			if err == nil {
				previous = ""
			}
		}
	}()
	return done
}

func prepareNamespaceReplacement(ctx context.Context, store, source, id string) (session *vfs.Session, closer io.Closer, err error) {
	maintenance, err := storage.BeginMaintenance(ctx, store)
	if err != nil {
		return nil, nil, err
	}
	defer func() {
		err = maintenance.YieldError(err)
		maintenance.Close()
	}()
	ctx = maintenance.Context()
	resolver, err := pack.Open(store, pack.OpenOptions{})
	if err != nil {
		return nil, nil, err
	}
	// As in prepareNativeEnrollment: the service knows the size of the store well
	// enough, and free space is looked up for every file.
	guard, err := storage.DefaultGuard(store)
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	budget := storage.SharedInventoryGuard{Guard: guard}
	storeBytes, err := budget.KnownBytes(ctx)
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	result, err := fold.Fold(ctx, fold.Session{ID: id, RolloutPath: source}, fold.FoldOptions{StoreDir: store, Apply: true, Opaque: true, ExistingReader: resolver, StoreBytes: storeBytes})
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	manifest, err := fold.LoadManifestPath(result.ManifestPath)
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	storage.NoteAdded(store, addedByFold(manifest))
	snapshot, err := retainCanonicalSnapshot(ctx, store, id, vfs.NativeFile{Path: source, Bytes: result.SourceBytes, SHA256: result.SourceSHA256}, budget)
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	reader := newRefreshingObjectReader(store, mountfs.NamespaceReader(store, resolver), resolver)
	session, err = vfs.OpenSession(ctx, vfs.SessionOptions{Root: store, ManifestPath: result.ManifestPath, Manifest: manifest, Reader: reader, NativeSnapshot: snapshot})
	if err != nil {
		_ = reader.Close()
		return nil, nil, err
	}
	return session, reader, nil
}

// publishClientDeletion records that a program deleted a folded file. If that has
// to wait because the file is being unfolded, the program waits too: a moment
// later there is an ordinary file to delete.
func publishClientDeletion(store string, state vfs.SessionState, route string) error {
	_, err := vfs.PublishSessionDeletion(store, state, route)
	if errors.Is(err, storage.ErrOperationLockHeld) || errors.Is(err, vfs.ErrSessionDeletionBusy) {
		if _, unfolding, requestErr := readRetirementRequest(store, state.SessionID); requestErr != nil || unfolding {
			return errors.Join(syscall.EAGAIN, requestErr, err)
		}
	}
	return err
}

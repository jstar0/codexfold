package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

func startNamespaceRetirement(ctx context.Context, filesystem *mountfs.Filesystem, store string, enabled func() bool, diagnostics io.Writer) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		previous, previousCleanup := "", ""
		for second := 0; ; second++ {
			if second != 0 {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
			if second%10 != 0 && !filesystem.DeletionsWaiting() {
				continue
			}
			// A cleanup that cannot run yet (a file that changed and is
			// preserved) must not hold up the rest.
			if cleanupErr := filesystem.RetryNativeCleanups(); cleanupErr != nil && cleanupErr.Error() != previousCleanup {
				fmt.Fprintf(diagnostics, "native cleanup: %v\n", cleanupErr)
				previousCleanup = cleanupErr.Error()
			}
			err := filesystem.RetireReplacedFiles(ctx)
			if err == nil && enabled() && !restoreAllInProgress(store) {
				err = foldWaitingReplacements(ctx, filesystem, store)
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

// Only the service's background folders use this. All access to the pair is
// under storeMaintenanceMu. Foreground file operations take neither lock.
var replacementPass struct {
	stop context.CancelFunc
	done <-chan struct{}
}

func foldWaitingReplacements(ctx context.Context, filesystem *mountfs.Filesystem, store string) error {
	if !storeMaintenanceMu.TryLock() {
		return nil
	}
	pass, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	replacementPass.stop, replacementPass.done = stop, done
	storeMaintenanceMu.Unlock()
	defer stop()
	defer close(done)
	return filesystem.FoldNativeReplacements(pass, func(_ context.Context, source, id string) (*vfs.Session, io.Closer, error) {
		// Stop picking up new files, but let this one finish. A shutdown or
		// foreground request can still interrupt work on the current file.
		return prepareNamespaceReplacement(ctx, store, source, id)
	})
}

func waitForReplacement(ctx context.Context) {
	if replacementPass.stop == nil {
		return
	}
	replacementPass.stop()
	select {
	case <-replacementPass.done:
		replacementPass.stop, replacementPass.done = nil, nil
	case <-ctx.Done():
	case <-time.After(250 * time.Millisecond):
	}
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
	result, err := fold.Fold(ctx, fold.Session{ID: id, RolloutPath: source}, fold.FoldOptions{StoreDir: store, Apply: true, Opaque: true, ExistingReader: resolver})
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	snapshot, err := retainCanonicalSnapshot(ctx, store, id, vfs.NativeFile{Path: source, Bytes: result.SourceBytes, SHA256: result.SourceSHA256}, nil)
	if err != nil {
		resolver.Close()
		return nil, nil, err
	}
	manifest, err := fold.LoadManifestPath(result.ManifestPath)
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

package mountfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

// FoldAgainOptions supplies the work FoldAgain cannot do itself.
type FoldAgainOptions struct {
	// Prepare folds everything current holds now under id and opens the result.
	Prepare func(ctx context.Context, current *vfs.Session, id string) (*vfs.Session, io.Closer, error)
	// Discard and ExternalWriter are the ones of EnrollOptions.
	Discard        func(id string) error
	ExternalWriter func(writable string) (bool, error)
	// Retiring reports whether the folded file id is being turned back into an
	// ordinary one.
	Retiring func(id string) (bool, error)
}

// FoldAgain folds the file at route anew, because much of what it holds was
// written after it was folded. It takes the file for a new one that has replaced
// the old, the way a program replaces a file by renaming another over it:
//
//  1. reserve id at route;
//  2. fold the present content under id, outside the locks. The file stays in
//     use, and a write in the meantime only means that this attempt is given up;
//  3. under the locks, let id take the route if the file is still exactly what
//     was folded and nobody has it open.
//
// RetireReplacedFiles then removes the old object. Until a pack is proven to
// hold the new one, its content is also kept as an ordinary file, as after every
// first fold.
func (f *Filesystem) FoldAgain(ctx context.Context, id, route string, observed NativeIdentity, options FoldAgainOptions) error {
	if !safeSessionID(id) || !namespaceFilePath(route) {
		return fmt.Errorf("%w: unsafe id or route", ErrEnrollmentRejected)
	}
	old, current, owner, err := f.reserveFoldAgain(id, route, observed)
	if err != nil {
		return err
	}
	defer owner.release()
	state := current.State()

	var session *vfs.Session
	var closer io.Closer
	cause := awaitFileClock(ctx, time.Unix(0, observed.ModTimeNs))
	if cause == nil {
		session, closer, cause = options.Prepare(ctx, current, id)
	}
	next := newSessionOwner(session, closer)
	if cause == nil && session == nil {
		cause = errors.New("no session")
	}
	var verified os.FileInfo
	if cause == nil {
		verified, cause = verifySameContent(ctx, current, session.State())
	}
	if cause == nil && options.ExternalWriter != nil {
		busy, err := options.ExternalWriter(current.MetadataPath())
		if err != nil {
			cause = fmt.Errorf("probe writers outside the mount: %w", err)
		} else if busy {
			cause = fmt.Errorf("%w: another process has the file open for writing", ErrEnrollmentRejected)
		}
	}

	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	giveUp := func(cause error) error {
		return f.abandonReservationLocked(id, next, options.Discard, cause)
	}
	after, err := storage.Lstat(current.MetadataPath())
	if err != nil || NativeFileIdentity(after) != observed || cause == nil && !sameFileVersion(verified, after) {
		// This is also why preparing it may have failed.
		return giveUp(fmt.Errorf("%w: the file changed while it was folded again", ErrEnrollmentRejected))
	}
	if cause != nil {
		return giveUp(fmt.Errorf("prepare the file to be folded again: %w", cause))
	}
	if err := f.foldAgainAllowedLocked(id, old, route); err != nil {
		return giveUp(err)
	}
	// Whoever else changes the folded file, or unfolds it, holds this lease.
	guard, free, err := vfs.TryAcquireWriterLeaseGuard(f.namespaceStore, old)
	if err != nil {
		return giveUp(err)
	}
	if !free {
		return giveUp(fmt.Errorf("%w: another process is changing the file", ErrEnrollmentRejected))
	}
	defer guard.Close()
	if err := f.unchangedElsewhereLocked(old, state, options.Retiring); err != nil {
		return giveUp(err)
	}
	if err := session.KeepAttributes(after); err != nil {
		return giveUp(err)
	}

	n := f.cloneManagedNamespaceLocked()
	hideManagedName(&n, old, route)
	n.Names[id] = managedName{Origin: route, Path: route}
	f.foldedNameLocked(&n, id, route)
	if err := f.publishManagedNamespaceLocked(n); err != nil && f.managedNamespace.Names[id].Path != route {
		// It never became visible. One that is visible but perhaps not on disk
		// yet stands, and RetireReplacedFiles waits until it is.
		return giveUp(err)
	}
	f.sessions[id], f.owners[id], f.paths[route] = session, next, id
	f.bumpNamespaceVersion()
	return nil
}

// Folded reports whether the file at route is a folded one.
func (f *Filesystem) Folded(route string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.paths[route] != ""
}

// reserveFoldAgain reserves id at route and returns the folded file that is
// there. The caller releases its owner.
func (f *Filesystem) reserveFoldAgain(id, route string, observed NativeIdentity) (string, *vfs.Session, *sessionOwner, error) {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	reject := func(reason string) (string, *vfs.Session, *sessionOwner, error) {
		return "", nil, nil, fmt.Errorf("%w: %s", ErrEnrollmentRejected, reason)
	}
	if f.namespaceStore == "" {
		return "", nil, nil, errors.New("folding again requires a managed store")
	}
	if _, used := f.managedNamespace.Names[id]; used {
		return reject("the id is already in use")
	}
	old := f.paths[route]
	current, owner := f.sessions[old], f.owners[old]
	if current == nil || f.managedNamespace.Names[old].Path != route {
		return reject("there is no folded file at the route")
	}
	if current.DeferredRecovery() != nil {
		return reject("the file is waiting for recovery")
	}
	for _, entry := range f.managedNamespace.Names {
		if entry.Pending && entry.Origin == route {
			return reject("the route is already claimed")
		}
	}
	if f.foldedFileOpenLocked(old) {
		return reject("the file is open")
	}
	if current.State().NativeSnapshot.Path != "" {
		return reject("the original of the last fold is still kept")
	}
	if info, err := os.Lstat(current.MetadataPath()); err != nil || NativeFileIdentity(info) != observed {
		return reject("the file changed after it was observed")
	}
	if !owner.acquire() {
		return reject("the file is being closed")
	}
	n := f.cloneManagedNamespaceLocked()
	n.Names[id] = managedName{Origin: route, Pending: true}
	if err := f.publishManagedNamespaceLocked(n); err != nil {
		return "", nil, nil, errors.Join(err, owner.release())
	}
	return old, current, owner, nil
}

// foldAgainAllowedLocked rejects letting id take route from old now.
func (f *Filesystem) foldAgainAllowedLocked(id, old, route string) error {
	entry, reason := f.managedNamespace.Names[id], ""
	switch {
	case !entry.Pending || entry.Origin != route:
		reason = "the reservation changed"
	case f.sessions[old] == nil || f.paths[route] != old || f.managedNamespace.Names[old].Path != route:
		reason = "the route belongs to another file now"
	case f.sessions[old].DeferredRecovery() != nil:
		reason = "the file is waiting for recovery"
	case f.foldedFileOpenLocked(old):
		reason = "the file is open"
	case f.foldPaused != nil && f.foldPaused():
		reason = "folding is paused for restore-all"
	default:
		return nil
	}
	return fmt.Errorf("%w: %s", ErrEnrollmentRejected, reason)
}

// unchangedElsewhereLocked rejects the folded file id if another process has
// changed it since it had state, or is about to unfold it. What this process has
// loaded does not tell. The caller holds the writer lease of id.
func (f *Filesystem) unchangedElsewhereLocked(id string, state vfs.SessionState, retiring func(string) (bool, error)) error {
	stored, err := vfs.InspectSessionState(filepath.Join(f.namespaceStore, "fs", "sessions", id, "state.json"))
	if err != nil {
		return err
	}
	if stored != state || f.sessions[id].State() != state {
		return fmt.Errorf("%w: the folded file changed while it was folded again", ErrEnrollmentRejected)
	}
	if retiring == nil {
		return nil
	}
	if busy, err := retiring(id); err != nil {
		return err
	} else if busy {
		return fmt.Errorf("%w: the file is being turned back into an ordinary one", ErrEnrollmentRejected)
	}
	return nil
}

// foldedFileOpenLocked reports whether anybody has the folded file id open. A
// reader counts too: it would never see what is written to the new object.
func (f *Filesystem) foldedFileOpenLocked(id string) bool {
	for _, handle := range f.handles {
		if handle.sessionID == id && handle.nativePath == "" {
			return true
		}
	}
	return false
}

// StaleFoldAgain reports whether id is a reservation of FoldAgain that an
// earlier daemon left behind. The file it was for is still there under its old
// id, so nothing that was prepared is of any use.
func (f *Filesystem) StaleFoldAgain(id string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	stale, ok := f.managedNamespace.Names[id]
	if !ok || !stale.Pending || stale.Path != "" {
		return false
	}
	for other, entry := range f.managedNamespace.Names {
		if other != id && entry.Path == stale.Origin {
			return true
		}
	}
	return false
}

// verifySameContent reads the folded file current to the end and compares it
// with the base of state. It returns what the file that carries current's
// changes was like before that.
func verifySameContent(ctx context.Context, current *vfs.Session, state vfs.SessionState) (os.FileInfo, error) {
	before, err := storage.Lstat(current.MetadataPath())
	if err != nil {
		return nil, err
	}
	reader, err := current.OpenReader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	digest := sha256.New()
	written, err := io.Copy(digest, io.NewSectionReader(readerAtContext{ctx, reader}, 0, reader.Size()))
	if err != nil {
		return nil, err
	}
	if written != state.BaseBytes || hex.EncodeToString(digest.Sum(nil)) != state.BaseSHA256 {
		return nil, fmt.Errorf("%w: the file no longer matches the folded bytes", ErrEnrollmentRejected)
	}
	return before, nil
}

// sameFileVersion reports whether nothing at all happened to a file between two
// looks at it with storage.Lstat. A program can write to a file and then set its
// old modification time again, but not the time of its last change. Where a disk
// has no such time, the answer is no.
func sameFileVersion(before, after os.FileInfo) bool {
	return storage.FileMetadataUnchanged(before, after)
}

type readerAtContext struct {
	ctx    context.Context
	reader *vfs.ReadHandle
}

func (r readerAtContext) ReadAt(destination []byte, offset int64) (int, error) {
	return r.reader.ReadAt(r.ctx, destination, offset)
}

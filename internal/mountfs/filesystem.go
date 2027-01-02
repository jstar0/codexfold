package mountfs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/nativezst"
	"github.com/jstar0/codexfold/internal/nsroots"
	"github.com/jstar0/codexfold/internal/replacefile"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

var (
	ErrManagedSessionDeletionInProgress = errors.New("managed session deletion publication is in progress")
	ErrManagedSessionRouteChanged       = errors.New("managed session route changed before owner retirement")
)

type Attr struct {
	Mode                uint32    `json:"mode"`
	UID                 uint32    `json:"uid"`
	GID                 uint32    `json:"gid"`
	Size                int64     `json:"size"`
	ModTime             time.Time `json:"mod_time"`
	ChangeTime          time.Time `json:"change_time"`
	AccessTime          time.Time `json:"access_time"`
	ObjectID            string    `json:"-"`
	DirectoryGeneration uint64    `json:"-"`
	// Names is how many names the file has, hard links included, if known.
	Names uint32 `json:"-"`
}

type SetAttrRequest struct {
	Valid      uint32
	Mode       uint32
	UID        uint32
	GID        uint32
	AccessTime time.Time
	ModTime    time.Time
}

type sessionOwner struct {
	mu         sync.Mutex
	closer     io.Closer
	references int
	retired    bool
	closeOnce  sync.Once
	closeErr   error
}

// newSessionOwner makes the session close what it reads from, closer, when the
// session is no longer served and no longer open.
func newSessionOwner(session *vfs.Session, closer io.Closer) *sessionOwner {
	if session == nil {
		return &sessionOwner{closer: closer}
	}
	session.Own(closer)
	return &sessionOwner{closer: session}
}

func (o *sessionOwner) acquire() bool {
	if o == nil {
		return true
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.retired {
		return false
	}
	o.references++
	return true
}

func (o *sessionOwner) release() error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	if o.references <= 0 {
		o.mu.Unlock()
		return errors.New("session owner reference underflow")
	}
	o.references--
	ready := o.retired && o.references == 0
	o.mu.Unlock()
	if ready {
		return o.close()
	}
	return nil
}

func (o *sessionOwner) retire() error {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	o.retired = true
	ready := o.references == 0
	o.mu.Unlock()
	if ready {
		return o.close()
	}
	return nil
}

func (o *sessionOwner) close() error {
	if o == nil {
		return nil
	}
	o.closeOnce.Do(func() {
		if o.closer != nil {
			o.closeErr = o.closer.Close()
		}
	})
	return o.closeErr
}

type fileHandle struct {
	mu         sync.Mutex
	path       string
	session    *vfs.Session
	owner      *sessionOwner
	native     *os.File
	nativePath string
	read       *vfs.ReadHandle
	write      *vfs.WriteHandle
	// folded serves a Codex .zst whose data blocks were released.
	folded *nativezst.Reader
	// sessionID is the folded file this handle was opened for. When that turns
	// back into an ordinary file, unfolded is the latter, and the next use of
	// the handle goes on there.
	sessionID string
	unfolded  atomic.Pointer[os.File]
	// unsynced is set by every change made through this handle and cleared
	// when this handle is synced, so a volume sync skips handles that wrote
	// nothing since: Go's Sync is F_FULLFSYNC on macOS, which flushes the
	// whole drive cache. The handle is then also in Filesystem.unsynced.
	unsynced bool
	id       uint64
}

type directoryState struct {
	generation uint64
	changedAt  time.Time
}

type Filesystem struct {
	mu sync.RWMutex
	// unsyncedMu guards unsynced, the handles a volume sync has to visit. It
	// is taken last: nothing else is locked while it is held.
	unsyncedMu       sync.Mutex
	unsynced         map[uint64]*fileHandle
	loadMu           sync.Mutex
	renameMu         sync.RWMutex
	namespaceStore   string
	namespaceSpare   string // a list that nobody uses, while starting
	managedNamespace managedNamespace
	// loadRetry bounds how long an unclassified session-load failure is retried
	// before it reaches Codex. A managed route stays registered while
	// enrollment swaps pack generations underneath it, so an access inside that
	// window must pause and continue instead of reporting a hard I/O failure.
	loadRetryBudget   time.Duration
	loadRetryInterval time.Duration
	loadRetrySleep    func(time.Duration)
	// loadRecorder receives one line per session-load incident transition:
	// first failure, recovery, and budget exhaustion. It is deliberately not
	// called per attempt, because a per-attempt line turns a single outage into
	// thousands of identical lines that hide the transition that mattered.
	loadRecorder      func(string)
	sessions          map[string]*vfs.Session
	owners            map[string]*sessionOwner
	paths             map[string]string
	retained          map[string]string
	nativeFirst       map[string]struct{}
	directories       map[string]struct{}
	directoryStates   map[string]directoryState
	handles           map[uint64]*fileHandle
	closingWriters    map[string]chan struct{} // by session; closed when the writer has let go
	next              uint64
	loader            func(string) (*vfs.Session, io.Closer, error)
	canonical         bool
	nativeRoot        string
	nativeJournalRoot string
	// failedReplacements remembers native replacements whose fold failed, so
	// the retirement loop does not fold the same unchanged file again every
	// few seconds. Guarded by mu.
	failedReplacements         map[string]failedNativeReplacement
	refreshNames               func(routes []string) error
	nativeMutationMu           sync.Mutex
	nativeInternalMutations    map[string]time.Time
	namespaceVersion           atomic.Uint64
	activeIO                   atomic.Int64
	lastIO                     atomic.Int64
	deletionPublisher          func(vfs.SessionState, string) error
	deletionRoom               func(sessionID string) error
	pendingManagedUnlinks      map[string]string
	publishingManagedDeletions map[string]struct{}
	deletedManagedSessions     map[string]struct{}
	stalePending               []string
	// abandoned holds the reservations that were given up but are still there,
	// each with what removes its leftovers.
	abandoned           map[string]func(string) error
	foldPaused          func() bool
	replacementFoldRest func(context.Context, time.Duration)
	replacementFoldStop func() bool
	// replacementStableFor and seenReplacements keep a native replacement as it
	// is until nobody has changed it for that long.
	replacementStableFor func() time.Duration
	seenReplacements     map[string]seenNativeReplacement
	preparedDiscard      func(string) error
	nativeZst            *nativezst.Source
	nativeZstRestoreMu   sync.Mutex
}

func New() *Filesystem {
	now := time.Now()
	filesystem := &Filesystem{
		sessions: make(map[string]*vfs.Session), owners: make(map[string]*sessionOwner),
		directoryStates: map[string]directoryState{"/": {generation: 1, changedAt: now}},
		handles:         make(map[uint64]*fileHandle), next: 1,
	}
	filesystem.namespaceVersion.Store(1)
	filesystem.lastIO.Store(time.Now().UnixNano())
	return filesystem
}

func NewCanonical() *Filesystem {
	now := time.Now()
	filesystem := &Filesystem{
		sessions: make(map[string]*vfs.Session), owners: make(map[string]*sessionOwner), paths: make(map[string]string),
		retained: make(map[string]string), nativeFirst: make(map[string]struct{}),
		directories:                map[string]struct{}{`/`: {}},
		directoryStates:            map[string]directoryState{`/`: {generation: 1, changedAt: now}},
		handles:                    make(map[uint64]*fileHandle),
		nativeInternalMutations:    make(map[string]time.Time),
		pendingManagedUnlinks:      make(map[string]string),
		publishingManagedDeletions: make(map[string]struct{}),
		deletedManagedSessions:     make(map[string]struct{}),
		next:                       1, canonical: true,
	}
	filesystem.namespaceVersion.Store(1)
	for _, root := range nsroots.Names() {
		filesystem.directories["/"+root] = struct{}{}
		filesystem.directoryStates["/"+root] = directoryState{generation: 1, changedAt: now}
	}
	filesystem.lastIO.Store(time.Now().UnixNano())
	return filesystem
}

func (f *Filesystem) IOIdleFor(duration time.Duration) bool {
	if f.activeIO.Load() != 0 {
		return false
	}
	last := f.lastIO.Load()
	return last == 0 || time.Since(time.Unix(0, last)) >= duration
}

func (f *Filesystem) beginIO() func() {
	f.activeIO.Add(1)
	return func() {
		f.lastIO.Store(time.Now().UnixNano())
		f.activeIO.Add(-1)
	}
}

const nativeInternalMutationSuppressionWindow = 2 * time.Second

func (f *Filesystem) markNativeInternalMutation(nativePath string) {
	if nativePath == "" {
		return
	}
	f.nativeMutationMu.Lock()
	if f.nativeInternalMutations == nil {
		f.nativeInternalMutations = make(map[string]time.Time)
	}
	f.nativeInternalMutations[filepath.Clean(nativePath)] = time.Now()
	f.nativeMutationMu.Unlock()
}

func (f *Filesystem) nativeInternalMutationSuppressed(nativePath string) bool {
	if nativePath == "" {
		return false
	}
	cleaned := filepath.Clean(nativePath)
	f.nativeMutationMu.Lock()
	defer f.nativeMutationMu.Unlock()
	changedAt, exists := f.nativeInternalMutations[cleaned]
	if !exists {
		return false
	}
	if time.Since(changedAt) <= nativeInternalMutationSuppressionWindow {
		return true
	}
	delete(f.nativeInternalMutations, cleaned)
	return false
}

func (f *Filesystem) NamespaceVersion() uint64 {
	return f.namespaceVersion.Load()
}

func (f *Filesystem) bumpNamespaceVersion() {
	f.namespaceVersion.Add(1)
}

func (f *Filesystem) bumpDirectoryGeneration(name string) {
	f.mu.Lock()
	f.bumpDirectoryGenerationLocked(cleanPath(name), time.Now())
	f.mu.Unlock()
}

func (f *Filesystem) bumpDirectoryGenerations(names []string) {
	if len(names) == 0 {
		return
	}
	now := time.Now()
	f.mu.Lock()
	for _, name := range names {
		f.bumpDirectoryGenerationLocked(cleanPath(name), now)
	}
	f.mu.Unlock()
}

func (f *Filesystem) bumpDirectoryGenerationLocked(name string, changedAt time.Time) {
	if name == "" || name == "." {
		name = "/"
	}
	state := f.ensureDirectoryStateLocked(name, changedAt)
	state.generation++
	if !changedAt.After(state.changedAt) {
		changedAt = state.changedAt.Add(time.Nanosecond)
	}
	state.changedAt = changedAt
	f.directoryStates[name] = state
}

func (f *Filesystem) ensureDirectoryStateLocked(name string, changedAt time.Time) directoryState {
	if f.directoryStates == nil {
		f.directoryStates = make(map[string]directoryState)
	}
	if state, exists := f.directoryStates[name]; exists {
		return state
	}
	if changedAt.IsZero() {
		changedAt = time.Now()
	}
	state := directoryState{generation: 1, changedAt: changedAt}
	f.directoryStates[name] = state
	return state
}

func (f *Filesystem) directoryAttr(name string, attribute Attr) Attr {
	cleaned := cleanPath(name)
	initialTime := attribute.ChangeTime
	if initialTime.IsZero() {
		initialTime = attribute.ModTime
	}
	f.mu.Lock()
	state := f.ensureDirectoryStateLocked(cleaned, initialTime)
	f.mu.Unlock()
	if attribute.ObjectID == "" {
		attribute.ObjectID = "synthetic:" + cleaned
	}
	attribute.DirectoryGeneration = state.generation
	if attribute.ModTime.IsZero() || attribute.ModTime.Before(state.changedAt) {
		attribute.ModTime = state.changedAt
	}
	if attribute.ChangeTime.IsZero() || attribute.ChangeTime.Before(state.changedAt) {
		attribute.ChangeTime = state.changedAt
	}
	if attribute.AccessTime.IsZero() {
		attribute.AccessTime = state.changedAt
	}
	return attribute
}

func (f *Filesystem) SetNativeRoot(root string) {
	if root != "" {
		root = filepath.Clean(root)
	}
	f.mu.Lock()
	f.nativeRoot = root
	f.nativeJournalRoot = ""
	if root != "" {
		f.nativeJournalRoot = filepath.Join(root, ".codexfold-native-journal")
	}
	for retained := range f.retained {
		delete(f.retained, retained)
	}
	for sessionID, session := range f.sessions {
		f.registerRetainedPathLocked(sessionID, session)
	}
	f.mu.Unlock()
}

// RecoverNativeAppendTransactions finishes an append that a version up to
// v0.4.0-beta.3 left half done. Writes no longer go through a journal.
func (f *Filesystem) RecoverNativeAppendTransactions() error {
	f.mu.RLock()
	root := f.nativeRoot
	journalRoot := f.nativeJournalRoot
	f.mu.RUnlock()
	if root == "" {
		return nil
	}
	return recoverNativeAppendTransactions(root, journalRoot)
}

func (f *Filesystem) AddSession(sessionID string, session *vfs.Session) error {
	return f.AddSessionOwned(sessionID, session, nil)
}

// AddSessionOwned transfers ownership of closer to the filesystem, including
// when validation or insertion fails.
func (f *Filesystem) AddSessionOwned(sessionID string, session *vfs.Session, closer io.Closer) error {
	owner := newSessionOwner(session, closer)
	if sessionID == "" || strings.ContainsAny(sessionID, "/\\\x00") || session == nil {
		return errors.Join(errors.New("safe session ID and session are required"), owner.retire())
	}
	f.mu.Lock()
	if _, deleted := f.deletedManagedSessions[sessionID]; deleted {
		f.mu.Unlock()
		return errors.Join(errors.New("managed session has a durable deletion tombstone"), owner.retire())
	}
	if _, exists := f.sessions[sessionID]; exists {
		f.mu.Unlock()
		return errors.Join(errors.New("session is already mounted"), owner.retire())
	}
	f.sessions[sessionID] = session
	f.owners[sessionID] = owner
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return nil
}

func (f *Filesystem) UpsertSession(sessionID string, session *vfs.Session) error {
	return f.UpsertSessionOwned(sessionID, session, nil)
}

// putSessionLocked serves sessionID from session. A file that is already served
// takes over what session knows and stays the one Session of that file, whoever
// has it open. The caller retires the owner it returns, which has what is no
// longer needed, after unlocking.
func (f *Filesystem) putSessionLocked(sessionID string, session *vfs.Session, owner *sessionOwner) (*sessionOwner, error) {
	current := f.sessions[sessionID]
	if current == session {
		return nil, nil
	}
	if current != nil {
		if adopted, err := current.Adopt(session); err != nil || adopted {
			return owner, err
		}
	}
	previous := f.owners[sessionID]
	f.sessions[sessionID], f.owners[sessionID] = session, owner
	return previous, nil
}

// UpsertSessionOwned transfers ownership of closer to the filesystem. What the
// session was read from before stays open while someone still reads from it.
func (f *Filesystem) UpsertSessionOwned(sessionID string, session *vfs.Session, closer io.Closer) error {
	owner := newSessionOwner(session, closer)
	if sessionID == "" || strings.ContainsAny(sessionID, "/\\\x00") || session == nil {
		return errors.Join(errors.New("safe session ID and session are required"), owner.retire())
	}
	f.mu.Lock()
	previous, err := f.putSessionLocked(sessionID, session, owner)
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return errors.Join(err, previous.retire())
}

func (f *Filesystem) AddSessionAt(sessionID string, name string, session *vfs.Session) error {
	return f.AddSessionAtOwned(sessionID, name, session, nil)
}

// AddSessionAtOwned is the canonical-namespace form of AddSessionOwned.
func (f *Filesystem) AddSessionAtOwned(sessionID string, name string, session *vfs.Session, closer io.Closer) error {
	owner := newSessionOwner(session, closer)
	cleaned := cleanPath(name)
	if !f.canonical || !safeSessionID(sessionID) || session == nil || !namespaceFilePath(cleaned) {
		return errors.Join(errors.New("canonical filesystem, safe session ID, path, and session are required"), owner.retire())
	}
	f.mu.Lock()
	cleaned, visible := f.namespaceRouteLocked(sessionID, cleaned)
	if !visible {
		f.mu.Unlock()
		return owner.retire()
	}
	if _, deleted := f.deletedManagedSessions[sessionID]; deleted {
		f.mu.Unlock()
		return errors.Join(errors.New("managed session has a durable deletion tombstone"), owner.retire())
	}
	if _, exists := f.sessions[sessionID]; exists {
		f.mu.Unlock()
		return errors.Join(errors.New("session is already mounted"), owner.retire())
	}
	if _, exists := f.paths[cleaned]; exists {
		f.mu.Unlock()
		return errors.Join(errors.New("session path is already mounted"), owner.retire())
	}
	f.ensureDirectoryChainLocked(path.Dir(cleaned))
	f.sessions[sessionID] = session
	f.owners[sessionID] = owner
	f.paths[cleaned] = sessionID
	f.bumpDirectoryGenerationLocked(path.Dir(cleaned), time.Now())
	delete(f.nativeFirst, sessionID)
	f.registerRetainedPathLocked(sessionID, session)
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return nil
}

func (f *Filesystem) UpsertSessionAt(sessionID string, name string, session *vfs.Session) error {
	return f.UpsertSessionAtOwned(sessionID, name, session, nil)
}

// UpsertSessionAtOwned is the canonical-namespace form of UpsertSessionOwned.
func (f *Filesystem) UpsertSessionAtOwned(sessionID string, name string, session *vfs.Session, closer io.Closer) error {
	owner := newSessionOwner(session, closer)
	cleaned := cleanPath(name)
	if !f.canonical || !safeSessionID(sessionID) || session == nil || !namespaceFilePath(cleaned) {
		return errors.Join(errors.New("canonical filesystem, safe session ID, path, and session are required"), owner.retire())
	}
	f.mu.Lock()
	cleaned, visible := f.namespaceRouteLocked(sessionID, cleaned)
	if !visible {
		f.mu.Unlock()
		return owner.retire()
	}
	if _, deleted := f.deletedManagedSessions[sessionID]; deleted {
		f.mu.Unlock()
		return errors.Join(errors.New("managed session has a durable deletion tombstone"), owner.retire())
	}
	if _, publishing := f.publishingManagedDeletions[sessionID]; publishing {
		f.mu.Unlock()
		return errors.Join(errors.New("managed session deletion publication is in progress"), owner.retire())
	}
	previous, err := f.putSessionLocked(sessionID, session, owner)
	if err != nil {
		f.mu.Unlock()
		return errors.Join(err, previous.retire())
	}
	f.ensureDirectoryChainLocked(path.Dir(cleaned))
	var previousPath string
	for route, currentID := range f.paths {
		if currentID == sessionID {
			previousPath = route
			delete(f.paths, route)
		}
	}
	if err := moveManagedMetadata(f.nativeRoot, previousPath, cleaned); err != nil {
		if previousPath != "" {
			f.paths[previousPath] = sessionID
		}
		f.mu.Unlock()
		return errors.Join(err, previous.retire())
	}
	f.paths[cleaned] = sessionID
	if previousPath != cleaned {
		now := time.Now()
		if previousPath != "" {
			f.bumpDirectoryGenerationLocked(path.Dir(previousPath), now)
		}
		f.bumpDirectoryGenerationLocked(path.Dir(cleaned), now)
	}
	delete(f.nativeFirst, sessionID)
	f.registerRetainedPathLocked(sessionID, f.sessions[sessionID])
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return previous.retire()
}

func (f *Filesystem) MoveSessionAt(sessionID string, name string) error {
	cleaned := cleanPath(name)
	if !f.canonical || !safeSessionID(sessionID) || !namespaceFilePath(cleaned) {
		return errors.New("canonical filesystem, safe session ID, and path are required")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	cleaned, visible := f.namespaceRouteLocked(sessionID, cleaned)
	if !visible {
		return nil
	}
	if _, publishing := f.publishingManagedDeletions[sessionID]; publishing {
		return errors.New("managed session deletion publication is in progress")
	}
	if _, exists := f.sessions[sessionID]; !exists {
		return os.ErrNotExist
	}
	f.ensureDirectoryChainLocked(path.Dir(cleaned))
	var previousPath string
	for route, currentID := range f.paths {
		if currentID == sessionID {
			previousPath = route
			delete(f.paths, route)
		}
	}
	if err := moveManagedMetadata(f.nativeRoot, previousPath, cleaned); err != nil {
		if previousPath != "" {
			f.paths[previousPath] = sessionID
		}
		return err
	}
	f.paths[cleaned] = sessionID
	if previousPath != cleaned {
		now := time.Now()
		if previousPath != "" {
			f.bumpDirectoryGenerationLocked(path.Dir(previousPath), now)
		}
		f.bumpDirectoryGenerationLocked(path.Dir(cleaned), now)
	}
	f.bumpNamespaceVersion()
	return nil
}

func (f *Filesystem) PreferNativeSession(sessionID string) error {
	return f.PreferNativeSessionWithCommit(sessionID, nil)
}

// PreferNativeSessionWithCommit publishes the durable authority marker while
// namespace opens are blocked. The native-first switch becomes observable only
// after commit succeeds.
func (f *Filesystem) PreferNativeSessionWithCommit(sessionID string, commit func() error) error {
	return f.PreferNativeSessionAtWithCommit(sessionID, "", commit)
}

func (f *Filesystem) PreferNativeSessionAtWithCommit(sessionID string, expectedRoute string, commit func() error) error {
	if !f.canonical || !safeSessionID(sessionID) {
		return errors.New("canonical filesystem and safe session ID are required")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, exists := f.sessions[sessionID]; !exists {
		return os.ErrNotExist
	}
	if expectedRoute != "" && f.paths[cleanPath(expectedRoute)] != sessionID {
		return errors.New("managed session route changed before native cutover")
	}
	if commit != nil {
		if err := commit(); err != nil {
			return err
		}
	}
	f.nativeFirst[sessionID] = struct{}{}
	return nil
}

func (f *Filesystem) RemoveSession(sessionID string) error {
	return f.RemoveSessionWithCommit(sessionID, nil)
}

// RemoveSessionWithCommit keeps route lookup serialized until the durable
// retirement authority is published. A crash after commit but before the
// in-memory maps are changed is safe because process state disappears while
// the durable marker remains.
func (f *Filesystem) RemoveSessionWithCommit(sessionID string, commit func() error) error {
	return f.RemoveSessionAtWithCommit(sessionID, "", commit)
}

func (f *Filesystem) RemoveSessionAtWithCommit(sessionID string, expectedRoute string, commit func() error) error {
	if !safeSessionID(sessionID) {
		return errors.New("safe session ID is required")
	}
	f.mu.Lock()
	if _, publishing := f.publishingManagedDeletions[sessionID]; publishing {
		f.mu.Unlock()
		return ErrManagedSessionDeletionInProgress
	}
	if _, exists := f.sessions[sessionID]; !exists {
		if commit != nil {
			if err := commit(); err != nil {
				f.mu.Unlock()
				return err
			}
		}
		f.mu.Unlock()
		return os.ErrNotExist
	}
	if expectedRoute != "" && f.paths[cleanPath(expectedRoute)] != sessionID {
		f.mu.Unlock()
		return ErrManagedSessionRouteChanged
	}
	if commit != nil {
		if err := commit(); err != nil {
			f.mu.Unlock()
			return err
		}
	}
	owner := f.owners[sessionID]
	delete(f.sessions, sessionID)
	delete(f.owners, sessionID)
	delete(f.nativeFirst, sessionID)
	for route, currentID := range f.paths {
		if currentID == sessionID {
			delete(f.paths, route)
			delete(f.pendingManagedUnlinks, route)
			f.bumpDirectoryGenerationLocked(path.Dir(route), time.Now())
			f.handOverReadersLocked(sessionID, route)
		}
	}
	for retained, currentID := range f.retained {
		if currentID == sessionID {
			delete(f.retained, retained)
		}
	}
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return owner.retire()
}

// CloseSessions retires every mounted session owner. Resources referenced by
// already-open file handles remain valid until those handles are released.
func (f *Filesystem) CloseSessions() error {
	f.mu.Lock()
	owners := make([]*sessionOwner, 0, len(f.owners))
	for _, owner := range f.owners {
		owners = append(owners, owner)
	}
	f.sessions = make(map[string]*vfs.Session)
	f.owners = make(map[string]*sessionOwner)
	for route := range f.paths {
		f.bumpDirectoryGenerationLocked(path.Dir(route), time.Now())
		delete(f.paths, route)
		delete(f.pendingManagedUnlinks, route)
	}
	for retained := range f.retained {
		delete(f.retained, retained)
	}
	for sessionID := range f.nativeFirst {
		delete(f.nativeFirst, sessionID)
	}
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	var result error
	for _, owner := range owners {
		result = errors.Join(result, owner.retire())
	}
	return result
}

func (f *Filesystem) SetSessionLoader(loader func(string) (*vfs.Session, error)) {
	if loader == nil {
		f.SetOwnedSessionLoader(nil)
		return
	}
	f.SetOwnedSessionLoader(func(sessionID string) (*vfs.Session, io.Closer, error) {
		session, err := loader(sessionID)
		return session, nil, err
	})
}

func (f *Filesystem) SetOwnedSessionLoader(loader func(string) (*vfs.Session, io.Closer, error)) {
	f.mu.Lock()
	f.loader = loader
	f.mu.Unlock()
}

// SetSessionDeletionPublisher installs the durable authority required before
// a canonical managed path can be unlinked.
func (f *Filesystem) SetSessionDeletionPublisher(publisher func(vfs.SessionState, string) error) {
	f.mu.Lock()
	f.deletionPublisher = publisher
	f.mu.Unlock()
}

// SetSessionDeletionRoom installs what makes sure that the publisher will not
// fail for want of space on the disk.
func (f *Filesystem) SetSessionDeletionRoom(room func(sessionID string) error) {
	f.mu.Lock()
	f.deletionRoom = room
	f.mu.Unlock()
}

// HideDeletedSessionAt keeps any native backing path from reappearing after a
// durable managed-session deletion, including after a daemon restart.
func (f *Filesystem) HideDeletedSessionAt(sessionID string, name string) error {
	cleaned := cleanPath(name)
	if !f.canonical || !safeSessionID(sessionID) || !namespaceFilePath(cleaned) {
		return errors.New("canonical filesystem, safe session ID, and path are required")
	}
	f.mu.Lock()
	f.deletedManagedSessions[sessionID] = struct{}{}
	// The same name may have been deleted, used again and deleted again.
	if _, exists := f.retained[cleaned]; exists {
		f.mu.Unlock()
		return nil
	}
	f.retained[cleaned] = sessionID
	f.bumpDirectoryGenerationLocked(path.Dir(cleaned), time.Now())
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return nil
}

func (f *Filesystem) ReadDir(name string) ([]string, syscall.Errno) {
	entries, errno := f.ReadDirEntries(name)
	if errno != 0 {
		return nil, errno
	}
	names := make([]string, len(entries))
	for index, entry := range entries {
		names[index] = entry.Name
	}
	return names, 0
}

// DirectoryEntry is one name in a folder. Mode holds only the type bits.
type DirectoryEntry struct {
	Name string
	Mode uint32
}

// ReadDirEntries lists a folder in the order of the names.
func (f *Filesystem) ReadDirEntries(name string) ([]DirectoryEntry, syscall.Errno) {
	version := f.namespaceVersion.Load()
	entries, errno := f.readDir(name)
	if !f.changedSince(version) {
		return entries, errno
	}
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	return f.readDir(name)
}

func (f *Filesystem) readDir(name string) ([]DirectoryEntry, syscall.Errno) {
	cleaned := cleanPath(name)
	if !f.canonical && cleaned != "/" {
		return nil, syscall.ENOTDIR
	}
	f.mu.RLock()
	if f.canonical {
		if !canonicalNamespacePath(cleaned) {
			f.mu.RUnlock()
			return nil, syscall.ENOTDIR
		}
		_, virtualDirectory := f.directories[cleaned]
		nativeRoot := f.nativeRoot
		if !virtualDirectory && nativeRoot == "" {
			f.mu.RUnlock()
			return nil, syscall.ENOTDIR
		}
		if !virtualDirectory && nativeRoot != "" {
			info, err := os.Stat(nativePathFromRoot(nativeRoot, cleaned))
			if err != nil || !info.IsDir() {
				f.mu.RUnlock()
				return nil, syscall.ENOTDIR
			}
		}
		types := make(map[string]uint32)
		hiddenEntries := make(map[string]struct{})
		for retained := range f.retained {
			if path.Dir(retained) == cleaned {
				if !f.managedNamespace.Native[retained] {
					hiddenEntries[path.Base(retained)] = struct{}{}
				}
			}
		}
		for pending := range f.managedNamespace.Cleanup {
			if path.Dir(pending) == cleaned {
				hiddenEntries[path.Base(pending)] = struct{}{}
			}
		}
		for directory := range f.directories {
			if directory != cleaned && path.Dir(directory) == cleaned {
				types[path.Base(directory)] = syscall.S_IFDIR
			}
		}
		for route := range f.paths {
			if path.Dir(route) == cleaned {
				types[path.Base(route)] = syscall.S_IFREG
			}
		}
		for route := range f.notLoadedLocked() {
			if path.Dir(route) == cleaned {
				types[path.Base(route)] = syscall.S_IFREG
			}
		}
		f.mu.RUnlock()
		if nativeRoot != "" && cleaned != "/" {
			if nativeEntries, err := os.ReadDir(nativePathFromRoot(nativeRoot, cleaned)); err == nil {
				for _, entry := range nativeEntries {
					if _, hidden := hiddenEntries[entry.Name()]; hidden {
						continue
					}
					if _, known := types[entry.Name()]; !known {
						types[entry.Name()] = typeBits(entry.Type())
					}
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, errnoFor(err)
			}
		}
		return directoryEntries(types), 0
	}
	types := make(map[string]uint32, len(f.sessions))
	for sessionID := range f.sessions {
		types[sessionID+".jsonl"] = syscall.S_IFREG
	}
	f.mu.RUnlock()
	return directoryEntries(types), 0
}

func directoryEntries(types map[string]uint32) []DirectoryEntry {
	entries := make([]DirectoryEntry, 0, len(types))
	for name, mode := range types {
		entries = append(entries, DirectoryEntry{Name: name, Mode: mode})
	}
	slices.SortFunc(entries, func(a, b DirectoryEntry) int { return strings.Compare(a.Name, b.Name) })
	return entries
}

func typeBits(mode os.FileMode) uint32 {
	switch {
	case mode&os.ModeSymlink != 0:
		return syscall.S_IFLNK
	case mode.IsDir():
		return syscall.S_IFDIR
	default:
		return syscall.S_IFREG
	}
}

// A lookup asks the store first and the native folder second. When a file is
// folded in between, it is in neither, so an answer from such a moment is asked
// for again while nothing can move.

// changedSince waits for a move that is under way.
func (f *Filesystem) changedSince(version uint64) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.namespaceVersion.Load() != version
}

// notLoadedLocked names the folded files that the store knows of but that could
// not be loaded. They must not look deleted: a program would put a new file
// there and hide them.
func (f *Filesystem) notLoadedLocked() map[string]struct{} {
	names := make(map[string]struct{})
	for id, entry := range f.managedNamespace.Names {
		if _, deleted := f.deletedManagedSessions[id]; entry.Path != "" && !entry.Pending && f.sessions[id] == nil && !deleted {
			names[entry.Path] = struct{}{}
		}
	}
	return names
}

func (f *Filesystem) notLoaded(name string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, found := f.notLoadedLocked()[name]
	return found
}

func (f *Filesystem) Getattr(name string) (Attr, syscall.Errno) {
	version := f.namespaceVersion.Load()
	attribute, errno := f.getattr(name)
	if errno != syscall.ENOENT || !f.changedSince(version) {
		return attribute, errno
	}
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	return f.getattr(name)
}

func (f *Filesystem) getattr(name string) (Attr, syscall.Errno) {
	cleaned := cleanPath(name)
	if cleaned == "/" {
		if nativePath, ok := f.nativeMetadataPath(cleaned); ok {
			if info, err := os.Lstat(nativePath); err == nil {
				return f.directoryAttr(cleaned, attrFromFileInfo(info, 0)), 0
			}
		}
		return f.directoryAttr(cleaned, syntheticAttr(syscall.S_IFDIR|0o700)), 0
	}
	if f.canonical {
		f.mu.RLock()
		_, directory := f.directories[cleaned]
		f.mu.RUnlock()
		if directory {
			if nativePath, ok := f.nativeMetadataPath(cleaned); ok {
				if info, err := os.Lstat(nativePath); err == nil {
					return f.directoryAttr(cleaned, attrFromFileInfo(info, 0)), 0
				}
			}
			return f.directoryAttr(cleaned, syntheticAttr(syscall.S_IFDIR|0o700)), 0
		}
		if session, _, errno := f.sessionForPath(cleaned); errno == 0 {
			return sessionAttr(session, f.managedObjectID(cleaned))
		}
		if nativePath, ok := f.nativePath(cleaned); ok {
			info, err := os.Lstat(nativePath)
			if err == nil {
				attribute := attrFromFileInfo(info, info.Size())
				if info.IsDir() {
					attribute = f.directoryAttr(cleaned, attribute)
				}
				return attribute, 0
			}
			if !errors.Is(err, os.ErrNotExist) {
				return Attr{}, errnoFor(err)
			}
		}
		if f.notLoaded(cleaned) {
			return Attr{}, syscall.EIO
		}
	}
	session, _, errno := f.sessionForPath(cleaned)
	if errno != 0 {
		return Attr{}, errno
	}
	return sessionAttr(session, "")
}

// HandleAttr answers for a file by its open handle. It is the only way to ask
// about one that was deleted or replaced while it stayed open.
func (f *Filesystem) HandleAttr(handleID uint64) (Attr, syscall.Errno) {
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return Attr{}, errno
	}
	defer handle.mu.Unlock()
	switch {
	case handle.native != nil:
		info, err := handle.native.Stat()
		if err != nil {
			return Attr{}, errnoFor(err)
		}
		return attrFromFileInfo(info, info.Size()), 0
	case handle.folded != nil:
		attribute := syntheticAttr(syscall.S_IFREG | 0o600)
		attribute.Size = handle.folded.Size()
		return attribute, 0
	default:
		return sessionAttr(handle.session, "")
	}
}

func sessionAttr(session *vfs.Session, objectID string) (Attr, syscall.Errno) {
	info, err := session.VisibleInfo()
	if err != nil {
		return Attr{}, errnoFor(err)
	}
	metadata, err := os.Lstat(session.MetadataPath())
	if err != nil {
		return Attr{}, errnoFor(err)
	}
	attribute := attrFromFileInfo(metadata, info.Size)
	attribute.ObjectID = objectID
	return attribute, 0
}

func (f *Filesystem) managedObjectID(name string) string {
	f.mu.RLock()
	sessionID := f.paths[name]
	f.mu.RUnlock()
	if sessionID == "" {
		return ""
	}
	return "managed:" + sessionID
}

func (f *Filesystem) SetAttributes(name string, request SetAttrRequest) syscall.Errno {
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	metadataPath, _, errno := f.metadataPath(name)
	if errno != 0 {
		return errno
	}
	info, err := os.Lstat(metadataPath)
	if err != nil {
		return errnoFor(err)
	}
	if request.Valid&fskitproto.SetAttrUID != 0 || request.Valid&fskitproto.SetAttrGID != 0 {
		uid, gid, _, _ := fileOwnershipAndTimes(info)
		if request.Valid&fskitproto.SetAttrUID != 0 {
			uid = request.UID
		}
		if request.Valid&fskitproto.SetAttrGID != 0 {
			gid = request.GID
		}
		if err := os.Chown(metadataPath, int(uid), int(gid)); err != nil {
			return errnoFor(err)
		}
	}
	if request.Valid&fskitproto.SetAttrMode != 0 {
		if err := os.Chmod(metadataPath, os.FileMode(request.Mode)&os.ModePerm); err != nil {
			return errnoFor(err)
		}
	}
	if request.Valid&(fskitproto.SetAttrAccessTime|fskitproto.SetAttrModifyTime) != 0 {
		_, _, accessTime, _ := fileOwnershipAndTimes(info)
		modifyTime := info.ModTime()
		if request.Valid&fskitproto.SetAttrAccessTime != 0 {
			accessTime = request.AccessTime
		}
		if request.Valid&fskitproto.SetAttrModifyTime != 0 {
			modifyTime = request.ModTime
		}
		if err := os.Chtimes(metadataPath, accessTime, modifyTime); err != nil {
			return errnoFor(err)
		}
	}
	return 0
}

func (f *Filesystem) GetXattr(name string, attribute string) ([]byte, syscall.Errno) {
	if attribute == nativezst.MarkerAttribute {
		return nil, xattrMissingErrno()
	}
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	xattrPath, managed, errno := f.xattrPath(name, false)
	if errno != 0 {
		return nil, errno
	}
	value, err := platformGetXattr(xattrPath, attribute)
	if err != nil {
		if managed && errors.Is(err, os.ErrNotExist) {
			return nil, xattrMissingErrno()
		}
		return nil, errnoFor(err)
	}
	return value, 0
}

func (f *Filesystem) SetXattr(name string, attribute string, value []byte, policy fskitproto.XattrPolicy) syscall.Errno {
	if attribute == "" || strings.ContainsRune(attribute, '\x00') {
		return syscall.EINVAL
	}
	if attribute == nativezst.MarkerAttribute {
		return syscall.EPERM
	}
	createCarrier := policy != fskitproto.XattrDelete
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	xattrPath, managed, errno := f.xattrPath(name, createCarrier)
	if errno != 0 {
		return errno
	}
	if policy == fskitproto.XattrDelete {
		if managed {
			if _, err := os.Lstat(xattrPath); errors.Is(err, os.ErrNotExist) {
				return xattrMissingErrno()
			} else if err != nil {
				return errnoFor(err)
			}
		}
		return errnoFor(platformRemoveXattr(xattrPath, attribute))
	}
	return errnoFor(platformSetXattr(xattrPath, attribute, value, policy))
}

func (f *Filesystem) ListXattrs(name string) ([]string, syscall.Errno) {
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	xattrPath, managed, errno := f.xattrPath(name, false)
	if errno != 0 {
		return nil, errno
	}
	attributes, err := platformListXattrs(xattrPath)
	if err != nil {
		if managed && errors.Is(err, os.ErrNotExist) {
			return []string{}, 0
		}
		return nil, errnoFor(err)
	}
	attributes = slices.DeleteFunc(attributes, func(attribute string) bool { return attribute == nativezst.MarkerAttribute })
	sort.Strings(attributes)
	return attributes, 0
}

func syntheticAttr(mode uint32) Attr {
	return Attr{
		Mode: mode, UID: uint32(os.Getuid()), GID: uint32(os.Getgid()),
	}
}

func attrFromFileInfo(info os.FileInfo, size int64) Attr {
	mode := uint32(info.Mode().Perm()) | typeBits(info.Mode())
	if size == 0 && !info.IsDir() {
		size = info.Size()
	}
	uid, gid, accessTime, changeTime := fileOwnershipAndTimes(info)
	return Attr{
		Mode: mode, UID: uid, GID: gid, Size: size,
		ModTime: info.ModTime(), ChangeTime: changeTime, AccessTime: accessTime,
		ObjectID: fileObjectIdentity(info), Names: fileNames(info),
	}
}

// For tests: called once a deleted name is free, before a file is created there.
var nameReused func()

func (f *Filesystem) Open(name string, flags int) (uint64, syscall.Errno) {
	cleaned := cleanPath(name)
	// Serialize namespace cutover against native descriptor creation, while
	// allowing unrelated foreground opens to proceed in parallel.
	f.renameMu.RLock()
	for flags&os.O_CREATE != 0 && f.nameDeleted(cleaned) {
		f.renameMu.RUnlock()
		if errno := f.reuseDeletedName(cleaned); errno != 0 {
			return 0, errno
		}
		if nameReused != nil {
			nameReused()
		}
		// Until this lock is held again, the background work may take the name
		// back, because there is no file yet.
		f.renameMu.RLock()
	}
	defer f.renameMu.RUnlock()
	endIO := f.beginIO()
	defer endIO()
	for range 4 {
		session, owner, errno := f.acquireSessionForPath(name)
		if errno != 0 {
			return f.openNative(name, flags, errno)
		}
		handle := &fileHandle{path: cleaned, session: session, sessionID: session.State().SessionID, owner: owner}
		errno = handle.openSession(flags)
		f.mu.Lock()
		if f.canonical && f.paths[cleaned] != handle.sessionID {
			// It has just become an ordinary file.
			f.mu.Unlock()
			_ = handle.close()
			continue
		}
		if errno != 0 {
			f.mu.Unlock()
			_ = handle.close()
			return 0, errno
		}
		handleID := f.next
		f.next++
		handle.id = handleID
		f.handles[handleID] = handle
		f.mu.Unlock()
		if handle.unsynced {
			handle.mu.Lock()
			handle.unsynced = false
			f.markUnsyncedLocked(handle)
			handle.mu.Unlock()
		}
		return handleID, 0
	}
	return 0, syscall.EAGAIN
}

// openSession opens a folded file. The handle belongs to nobody else yet.
func (h *fileHandle) openSession(flags int) syscall.Errno {
	access := flags & (os.O_WRONLY | os.O_RDWR)
	if access != os.O_WRONLY {
		reader, err := h.session.OpenReader()
		if err != nil {
			return errnoFor(err)
		}
		h.read = reader
	}
	if access == os.O_WRONLY || access == os.O_RDWR {
		writer, err := h.session.OpenForegroundWriter()
		if err != nil {
			return errnoFor(err)
		}
		h.write = writer
		if flags&os.O_TRUNC != 0 {
			h.unsynced = true
			if err := writer.Truncate(context.Background(), 0); err != nil {
				return errnoFor(err)
			}
		}
	}
	return 0
}

// openNative opens an ordinary file, or says notFolded when there is none.
func (f *Filesystem) openNative(name string, flags int, notFolded syscall.Errno) (uint64, syscall.Errno) {
	if !f.canonical {
		return 0, notFolded
	}
	nativePath, ok := f.nativePath(cleanPath(name))
	if !ok {
		return 0, notFolded
	}
	if reader, foldedErrno, folded := f.openFoldedNative(nativePath, flags); folded {
		if foldedErrno != 0 {
			return 0, foldedErrno
		}
		f.mu.Lock()
		handleID := f.next
		f.next++
		f.handles[handleID] = &fileHandle{id: handleID, path: cleanPath(name), nativePath: nativePath, folded: reader}
		f.mu.Unlock()
		return handleID, 0
	}
	if _, err := os.Lstat(nativePath); errors.Is(err, os.ErrNotExist) && f.notLoaded(cleanPath(name)) {
		return 0, syscall.EIO
	}
	// Every write arrives with its offset, so the descriptor must honour
	// it: O_APPEND would send a resent page to the end of the file.
	native, err := openNative(nativePath, flags&^os.O_APPEND)
	if err != nil {
		return 0, errnoFor(err)
	}
	f.mu.Lock()
	handleID := f.next
	f.next++
	f.handles[handleID] = &fileHandle{
		id: handleID, path: cleanPath(name), native: native, nativePath: nativePath,
	}
	f.mu.Unlock()
	return handleID, 0
}

// markUnsyncedLocked records a change made through handle, whose mu is held.
func (f *Filesystem) markUnsyncedLocked(handle *fileHandle) {
	if handle.unsynced {
		return
	}
	handle.unsynced = true
	f.unsyncedMu.Lock()
	if f.unsynced == nil {
		f.unsynced = make(map[uint64]*fileHandle)
	}
	f.unsynced[handle.id] = handle
	f.unsyncedMu.Unlock()
}

// markSyncedLocked records that handle, whose mu is held, has been synced.
func (f *Filesystem) markSyncedLocked(handle *fileHandle) {
	if !handle.unsynced {
		return
	}
	handle.unsynced = false
	f.unsyncedMu.Lock()
	delete(f.unsynced, handle.id)
	f.unsyncedMu.Unlock()
}

func (f *Filesystem) Read(handleID uint64, destination []byte, offset int64) (int, syscall.Errno) {
	endIO := f.beginIO()
	defer endIO()
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return 0, syscall.EBADF
	}
	defer handle.mu.Unlock()
	if handle.folded != nil {
		n, err := handle.folded.ReadAt(destination, offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return n, syscall.EIO
		}
		return n, 0
	}
	if handle.native != nil {
		n, err := handle.native.ReadAt(destination, offset)
		if err != nil && !errors.Is(err, io.EOF) {
			return n, errnoFor(err)
		}
		return n, 0
	}
	if errno := followReader(handle); errno != 0 {
		return 0, errno
	}
	n, err := handle.read.ReadAt(context.Background(), destination, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		errno := errnoFor(err)
		if errno != syscall.EIO {
			return n, errno
		}
		// An unclassified read failure is the shape a pack generation swap
		// produces: this handle's resolver was opened against a generation that
		// is no longer current, so retrying the same resolver would fail
		// identically forever. Reload the session once and retry against the
		// current generation. A plain retry is not enough here.
		retried, retryErrno := f.rereadThroughReloadedSession(handle, destination, offset)
		if retryErrno == 0 {
			return retried, 0
		}
		return n, retryErrno
	}
	return n, 0
}

// rereadThroughReloadedSession replaces one read-only managed handle's session
// and reader with a freshly loaded generation, then retries the read exactly
// once. It refuses to touch a handle that owns a writer or native file, because
// replacing those would abandon append state. On any failure the handle keeps
// its original session and reader so the caller can report the original errno.
func (f *Filesystem) rereadThroughReloadedSession(handle *fileHandle, destination []byte, offset int64) (int, syscall.Errno) {
	if handle.write != nil || handle.native != nil || handle.session == nil {
		return 0, syscall.EIO
	}
	sessionID := handle.session.State().SessionID
	if sessionID == "" {
		return 0, syscall.EIO
	}
	session, owner, errno := f.loadSession(sessionID, true)
	if errno != 0 {
		return 0, errno
	}
	if owner != nil && !owner.acquire() {
		return 0, syscall.EIO
	}
	reader, err := session.OpenReader()
	if err != nil {
		_ = owner.release()
		return 0, errnoFor(err)
	}
	n, readErr := reader.ReadAt(context.Background(), destination, offset)
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		_ = reader.Close()
		_ = owner.release()
		return 0, errnoFor(readErr)
	}
	previousReader := handle.read
	previousOwner := handle.owner
	handle.session = session
	handle.owner = owner
	handle.read = reader
	if previousReader != nil {
		_ = previousReader.Close()
	}
	_ = previousOwner.release()
	f.recordSessionLoad("session_read_reloaded", sessionID, 1, 0, syscall.EIO)
	return n, 0
}

// StreamNativeRead exposes only a stable, ordinary native file range to the
// Darwin FSKit transport. Virtual sessions and files with a pending append
// deliberately return handled=false so the caller can use the normal buffered
// path.
func (f *Filesystem) StreamNativeRead(handleID uint64, offset int64, length int, stream func(*os.File, int64, int) (int, error)) (handled bool, n int, err error) {
	if offset < 0 || length < 0 || stream == nil {
		return true, 0, errors.New("invalid native stream read")
	}
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return true, 0, errno
	}
	defer handle.mu.Unlock()
	if handle.native == nil {
		return false, 0, nil
	}
	info, statErr := handle.native.Stat()
	if statErr != nil {
		return true, 0, statErr
	}
	if !info.Mode().IsRegular() {
		return false, 0, nil
	}
	if remaining := max(info.Size()-offset, 0); int64(length) > remaining {
		length = int(remaining)
	}
	n, err = stream(handle.native, offset, length)
	if err == nil && (n < 0 || n > length) {
		err = errors.New("native stream callback returned an invalid byte count")
	}
	return true, n, err
}

// StreamBufferedRead keeps the file handle stable while emitting a bounded
// sequence of chunks. The callback receives the complete response length on
// every call so transports can write their framing before the first chunk.
func (f *Filesystem) StreamBufferedRead(handleID uint64, offset int64, length int, chunkBytes int, stream func(total int, chunk []byte) error) (n int, err error) {
	if offset < 0 || length < 0 || chunkBytes <= 0 || stream == nil {
		return 0, errors.New("invalid buffered stream read")
	}
	endIO := f.beginIO()
	defer endIO()
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return 0, errno
	}
	defer handle.mu.Unlock()

	var size int64
	if handle.folded != nil {
		size = handle.folded.Size()
	} else if handle.native != nil {
		info, err := handle.native.Stat()
		if err != nil {
			return 0, err
		}
		size = info.Size()
	} else {
		if errno := followReader(handle); errno != 0 {
			return 0, errno
		}
		size = handle.read.Size()
	}

	total := length
	if offset >= size {
		total = 0
	} else if remaining := size - offset; int64(total) > remaining {
		total = int(remaining)
	}
	if total == 0 {
		return 0, stream(0, nil)
	}
	if chunkBytes > total {
		chunkBytes = total
	}
	buffer := make([]byte, chunkBytes)
	for n < total {
		need := min(len(buffer), total-n)
		var count int
		var readErr error
		if handle.folded != nil {
			count, readErr = handle.folded.ReadAt(buffer[:need], offset+int64(n))
		} else if handle.native != nil {
			count, readErr = handle.native.ReadAt(buffer[:need], offset+int64(n))
		} else {
			count, readErr = handle.read.ReadAt(context.Background(), buffer[:need], offset+int64(n))
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return n, readErr
		}
		if count <= 0 || count > need {
			return n, io.ErrUnexpectedEOF
		}
		if err := stream(total, buffer[:count]); err != nil {
			return n, err
		}
		n += count
		if count != need {
			return n, io.ErrUnexpectedEOF
		}
	}
	return n, nil
}

// WithNativeReadFD keeps the handle locked while the
// caller transfers a read-only native descriptor to a cooperating transport.
// The callback must not retain the *os.File; the receiver owns the duplicated
// descriptor created by the OS descriptor-transfer operation.
func (f *Filesystem) WithNativeReadFD(handleID uint64, send func(*os.File) error) (handled bool, err error) {
	if send == nil {
		return true, errors.New("native descriptor callback is required")
	}
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return true, errno
	}
	defer handle.mu.Unlock()
	if handle.native == nil {
		return false, nil
	}
	if info, statErr := handle.native.Stat(); statErr != nil {
		return true, statErr
	} else if !info.Mode().IsRegular() {
		return false, nil
	}
	return true, send(handle.native)
}

// Write puts data at offset, exactly as pwrite(2) would, for folded and
// unfolded files alike. It never looks at what the bytes mean: guessing from
// the content whether a write was "really" an append is what once appended
// resent pages to the end of folded files.
func (f *Filesystem) Write(handleID uint64, data []byte, offset int64) (int, syscall.Errno) {
	endIO := f.beginIO()
	defer endIO()
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return 0, syscall.EBADF
	}
	defer handle.mu.Unlock()
	f.markUnsyncedLocked(handle)
	if handle.native != nil {
		f.markNativeInternalMutation(handle.nativePath)
		n, err := handle.native.WriteAt(data, offset)
		return n, errnoFor(err)
	}
	if handle.write == nil {
		return 0, syscall.EBADF
	}
	n, err := handle.write.WriteAt(context.Background(), data, offset)
	return n, errnoFor(err)
}

func (f *Filesystem) Truncate(handleID uint64, size int64) syscall.Errno {
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return syscall.EBADF
	}
	defer handle.mu.Unlock()
	f.markUnsyncedLocked(handle)
	if handle.native != nil {
		f.markNativeInternalMutation(handle.nativePath)
		return errnoFor(handle.native.Truncate(size))
	}
	if handle.write == nil {
		return syscall.EBADF
	}
	return errnoFor(handle.write.Truncate(context.Background(), size))
}

func (f *Filesystem) TruncatePath(name string, size int64) syscall.Errno {
	f.renameMu.RLock()
	defer f.renameMu.RUnlock()
	session, owner, errno := f.acquireSessionForPath(name)
	if errno != 0 {
		if f.canonical {
			if nativePath, ok := f.nativePath(cleanPath(name)); ok {
				if err := f.restoreFoldedNative(nativePath); err != nil {
					return errnoFor(err)
				}
				f.markNativeInternalMutation(nativePath)
				return errnoFor(os.Truncate(nativePath, size))
			}
		}
		return errno
	}
	defer owner.release()
	if handle := f.lockActiveWriter(session); handle != nil {
		defer handle.mu.Unlock()
		f.markUnsyncedLocked(handle)
		return errnoFor(handle.write.Truncate(context.Background(), size))
	}
	writer, err := session.OpenForegroundWriter()
	if err != nil {
		return errnoFor(err)
	}
	truncateErr := writer.Truncate(context.Background(), size)
	closeErr := writer.Close()
	if truncateErr != nil {
		return errnoFor(truncateErr)
	}
	return errnoFor(closeErr)
}

func (f *Filesystem) lockActiveWriter(session *vfs.Session) *fileHandle {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, handle := range f.handles {
		if handle.session == session && handle.write != nil {
			handle.mu.Lock()
			return handle
		}
	}
	return nil
}

func (f *Filesystem) Fsync(handleID uint64) syscall.Errno {
	return f.fsync(handleID, false)
}

// fsync syncs one handle. onlyWritten skips a handle that changed nothing
// since it was last synced; an explicit fsync of a handle always syncs.
func (f *Filesystem) fsync(handleID uint64, onlyWritten bool) syscall.Errno {
	handle, errno := f.lockHandle(handleID)
	if errno != 0 {
		return errno
	}
	if handle.read != nil && handle.write == nil {
		// Opened for reading. A sync is about the file, so it covers what
		// another handle wrote into it.
		session := handle.session
		handle.mu.Unlock()
		if handle = f.lockActiveWriter(session); handle == nil {
			return 0
		}
		onlyWritten = true
	}
	defer handle.mu.Unlock()
	if onlyWritten && !handle.unsynced {
		return 0
	}
	var err error
	switch {
	case handle.native != nil:
		err = syncNative(handle.native)
	case handle.write != nil:
		err = handle.write.Sync()
	}
	if err != nil {
		return errnoFor(err)
	}
	f.markSyncedLocked(handle)
	return 0
}

// Flush reports a stale handle; writes are already in their file.
func (f *Filesystem) Flush(handleID uint64) syscall.Errno {
	_, errno := f.handle(handleID)
	return errno
}

func (f *Filesystem) Release(handleID uint64) syscall.Errno {
	f.mu.Lock()
	handle, ok := f.handles[handleID]
	delete(f.handles, handleID)
	if ok && handle.write != nil {
		defer f.writerClosesLocked(handle.sessionID)()
	}
	f.mu.Unlock()
	if !ok {
		return syscall.EBADF
	}
	handle.lock()
	defer handle.mu.Unlock()
	// Release commits and closes what the handle wrote; a volume sync has
	// nothing left to do for it.
	f.markSyncedLocked(handle)
	return errnoFor(handle.close())
}

// ReleaseAll closes every file that programs had open. It is for the time after a
// mount is gone, when nobody is left to close them.
func (f *Filesystem) ReleaseAll() error {
	f.mu.RLock()
	open := slices.Collect(maps.Keys(f.handles))
	f.mu.RUnlock()
	var failed error
	for _, handle := range open {
		if errno := f.Release(handle); errno != 0 && errno != syscall.EBADF {
			failed = errno
		}
	}
	return failed
}

// writerClosesLocked records that the writer of a session is being closed,
// until the function that it returns is called.
func (f *Filesystem) writerClosesLocked(sessionID string) (closed func()) {
	if f.closingWriters == nil {
		f.closingWriters = make(map[string]chan struct{})
	}
	done := make(chan struct{})
	f.closingWriters[sessionID] = done
	return func() {
		f.mu.Lock()
		// The next writer may have come and gone in the meantime.
		if f.closingWriters[sessionID] == done {
			delete(f.closingWriters, sessionID)
		}
		f.mu.Unlock()
		close(done)
	}
}

// waitForClosingWriter waits until the writer of a file that is being closed
// has let go of it. It returns false if there is none.
func (f *Filesystem) waitForClosingWriter(name string) bool {
	f.mu.RLock()
	done := f.closingWriters[f.paths[cleanPath(name)]]
	f.mu.RUnlock()
	if done == nil {
		return false
	}
	<-done
	return true
}

func (h *fileHandle) close() error {
	if h.folded != nil {
		return h.folded.Close()
	}
	if h.native != nil {
		return h.native.Close()
	}
	var result error
	if h.read != nil {
		result = errors.Join(result, h.read.Close())
	}
	if h.write != nil {
		result = errors.Join(result, h.write.Close())
	}
	return errors.Join(result, h.owner.release())
}

// lock also moves the handle to the ordinary file that took the place of the
// folded one, if that has happened.
func (h *fileHandle) lock() {
	h.mu.Lock()
	if native := h.unfolded.Swap(nil); native != nil {
		_ = h.close()
		h.read, h.owner, h.native = nil, nil, native
	}
}

// handOverReadersLocked gives everyone who has the folded file open for reading
// the ordinary file that is taking its place. They would otherwise never see
// what is written later, and the kernel takes the end that a reader reports for
// the end of the file and puts the next append there.
func (f *Filesystem) handOverReadersLocked(sessionID, name string) {
	if f.nativeRoot == "" {
		return
	}
	nativePath := nativePathFromRoot(f.nativeRoot, name)
	for _, handle := range f.handles {
		if handle.sessionID != sessionID || handle.nativePath != "" || handle.write != nil {
			continue
		}
		native, err := openNative(nativePath, os.O_RDONLY)
		if err != nil {
			continue // there is none; what was folded stays readable
		}
		handle.path, handle.nativePath = name, nativePath
		handle.unfolded.Store(native)
	}
}

// followReader lets a handle that stays open see what was written after it was
// opened, including through other handles.
func followReader(handle *fileHandle) syscall.Errno {
	if handle.read == nil {
		return syscall.EBADF
	}
	current, err := handle.read.Follow()
	if err != nil {
		return errnoFor(err)
	}
	if current {
		return 0
	}
	return refreshReader(handle)
}

func refreshReader(handle *fileHandle) syscall.Errno {
	reader, err := handle.session.OpenReader()
	if err != nil {
		return errnoFor(err)
	}
	old := handle.read
	handle.read = reader
	if old != nil {
		if err := old.Close(); err != nil {
			return errnoFor(err)
		}
	}
	return 0
}

func (f *Filesystem) Mkdir(name string, _ uint32) syscall.Errno {
	cleaned := cleanPath(name)
	if !f.canonical || cleaned == "" || cleaned == "/" || !canonicalNamespacePath(cleaned) {
		return syscall.EPERM
	}
	f.mu.Lock()
	if _, exists := f.directories[cleaned]; exists {
		f.mu.Unlock()
		return syscall.EEXIST
	}
	if _, exists := f.paths[cleaned]; exists {
		f.mu.Unlock()
		return syscall.EEXIST
	}
	root := f.nativeRoot
	_, virtualParent := f.directories[path.Dir(cleaned)]
	f.mu.Unlock()
	if !virtualParent && root == "" {
		return syscall.ENOENT
	}
	if root != "" {
		if err := os.Mkdir(nativePathFromRoot(root, cleaned), 0o700); err != nil {
			return errnoFor(err)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.directories[cleaned] = struct{}{}
	f.ensureDirectoryStateLocked(cleaned, time.Now())
	f.bumpDirectoryGenerationLocked(path.Dir(cleaned), time.Now())
	f.bumpNamespaceVersion()
	return 0
}

func (f *Filesystem) Rename(oldName string, newName string) syscall.Errno {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	endIO := f.beginIO()
	defer endIO()
	if !f.canonical {
		return syscall.EPERM
	}
	oldPath, newPath := cleanPath(oldName), cleanPath(newName)
	openUnlinkRename := fskitOpenUnlinkPath(newPath) && path.Dir(oldPath) == path.Dir(newPath)
	if !namespaceFilePath(oldPath) || !namespaceFilePath(newPath) ||
		(fskitOpenUnlinkPath(newPath) && !openUnlinkRename) {
		return syscall.EPERM
	}
	if oldPath == newPath {
		_, errno := f.getattr(oldPath)
		return errno
	}
	f.mu.Lock()
	sessionID, exists := f.paths[oldPath]
	for _, id := range []string{sessionID, f.paths[newPath]} {
		if session := f.sessions[id]; session != nil {
			if err := session.DeferredRecovery(); err != nil {
				f.mu.Unlock()
				return errnoFor(err)
			}
		}
	}
	if !exists {
		if _, hidden := f.retained[oldPath]; hidden && !f.managedNamespace.Native[oldPath] {
			f.mu.Unlock()
			return syscall.ENOENT
		}
		root := f.nativeRoot
		oldNative := nativePathFromRoot(root, oldPath)
		newNative := nativePathFromRoot(root, newPath)
		importTarget := f.takesPlaceLocked(oldPath, newPath)
		f.mu.Unlock()
		if root == "" {
			return syscall.ENOENT
		}
		if importTarget && namespaceFilePath(newPath) {
			return f.importNative(oldPath, newPath, renameNative, false)
		}
		if err := renameNative(oldNative, newNative); err != nil {
			return errnoFor(err)
		}
		f.mu.Lock()
		f.detachHandlesLocked(newPath)
		for _, handle := range f.handles {
			if handle.path == oldPath {
				handle.path = newPath
				handle.nativePath = newNative
			}
		}
		f.bumpDirectoryGenerationLocked(path.Dir(oldPath), time.Now())
		f.bumpDirectoryGenerationLocked(path.Dir(newPath), time.Now())
		f.mu.Unlock()
		f.bumpNamespaceVersion()
		return 0
	}
	if _, pending := f.pendingManagedUnlinks[oldPath]; pending {
		f.mu.Unlock()
		return syscall.EPERM
	}
	if _, exists := f.directories[path.Dir(newPath)]; !exists {
		root := f.nativeRoot
		info, err := os.Stat(nativePathFromRoot(root, path.Dir(newPath)))
		if root == "" || err != nil || !info.IsDir() {
			f.mu.Unlock()
			return syscall.ENOENT
		}
	}
	if !openUnlinkRename {
		return f.renameManagedLocked(sessionID, oldPath, newPath)
	}
	if openUnlinkRename {
		publisher := f.deletionPublisher
		session := f.sessions[sessionID]
		if publisher == nil || session == nil {
			f.mu.Unlock()
			return syscall.EPERM
		}
		if _, publishing := f.publishingManagedDeletions[sessionID]; publishing {
			f.mu.Unlock()
			return syscall.EBUSY
		}
		if err := moveManagedXattrCarrier(f.nativeRoot, oldPath, newPath); err != nil {
			f.mu.Unlock()
			return errnoFor(err)
		}
		f.publishingManagedDeletions[sessionID] = struct{}{}
		state := session.State()
		f.mu.Unlock()
		publishErr := publisher(state, oldPath)
		f.mu.Lock()
		delete(f.publishingManagedDeletions, sessionID)
		if f.paths[oldPath] != sessionID || f.sessions[sessionID] != session {
			rollbackErr := moveManagedXattrCarrier(f.nativeRoot, newPath, oldPath)
			f.mu.Unlock()
			return errnoFor(errors.Join(errors.New("managed session changed during deletion publication"), rollbackErr))
		}
		if err := f.recordDeletionLocked(sessionID, oldPath, publishErr); err != nil {
			rollbackErr := moveManagedXattrCarrier(f.nativeRoot, newPath, oldPath)
			f.mu.Unlock()
			return errnoFor(errors.Join(err, rollbackErr))
		}
		f.pendingManagedUnlinks[newPath] = sessionID
		if f.namespaceStore != "" {
			// Deletion authority names oldPath; the temporary open-unlink name
			// must never become the route a restart or purge compares against.
			n := f.cloneManagedNamespaceLocked()
			hideManagedName(&n, sessionID, oldPath)
			if err := f.publishManagedNamespaceLocked(n); err != nil {
				f.managedNamespace = n
			}
		}
	} else if err := moveManagedXattrCarrier(f.nativeRoot, oldPath, newPath); err != nil {
		f.mu.Unlock()
		return errnoFor(err)
	}
	delete(f.paths, oldPath)
	f.paths[newPath] = sessionID
	now := time.Now()
	f.bumpDirectoryGenerationLocked(path.Dir(oldPath), now)
	if path.Dir(newPath) != path.Dir(oldPath) {
		f.bumpDirectoryGenerationLocked(path.Dir(newPath), now)
	}
	for _, handle := range f.handles {
		if handle.path == oldPath {
			handle.path = newPath
		}
	}
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return 0
}

// CanUnlink tells whether Unlink would fail, and deletes nothing. Windows asks
// for this, because a program hears nothing of what happens to its deletion.
func (f *Filesystem) CanUnlink(name string) syscall.Errno {
	if !f.canonical {
		return syscall.EPERM
	}
	cleaned := cleanPath(name)
	f.mu.RLock()
	sessionID, managed := f.paths[cleaned]
	_, pending := f.pendingManagedUnlinks[cleaned]
	session, publisher, room := f.sessions[sessionID], f.deletionPublisher, f.deletionRoom
	f.mu.RUnlock()
	if !managed {
		_, errno := f.Getattr(cleaned)
		return errno
	}
	if pending {
		return 0
	}
	if publisher == nil || session == nil || fskitOpenUnlinkPath(cleaned) {
		return syscall.EPERM
	}
	if err := session.DeferredRecovery(); err != nil {
		return errnoFor(err)
	}
	if room != nil {
		return errnoFor(room(sessionID))
	}
	return 0
}

// Unlink deletes a file. If CodexFold is turning it back into an ordinary one
// at this moment, that is waited for.
func (f *Filesystem) Unlink(name string) syscall.Errno {
	for deadline := time.Now().Add(unlinkPatience); ; time.Sleep(10 * time.Millisecond) {
		errno := f.unlink(name)
		if errno != syscall.EAGAIN {
			return errno
		}
		if time.Now().After(deadline) {
			return syscall.EBUSY
		}
	}
}

func (f *Filesystem) unlink(name string) syscall.Errno {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	if !f.canonical {
		return syscall.EPERM
	}
	cleaned := cleanPath(name)
	f.mu.Lock()
	sessionID, managed := f.paths[cleaned]
	if managed {
		owner := f.owners[sessionID]
		if pendingSessionID, pending := f.pendingManagedUnlinks[cleaned]; pending {
			if pendingSessionID != sessionID {
				f.mu.Unlock()
				return syscall.EIO
			}
		} else {
			publisher := f.deletionPublisher
			session := f.sessions[sessionID]
			if publisher == nil || session == nil || fskitOpenUnlinkPath(cleaned) {
				f.mu.Unlock()
				return syscall.EPERM
			}
			if err := session.DeferredRecovery(); err != nil {
				f.mu.Unlock()
				return errnoFor(err)
			}
			if _, publishing := f.publishingManagedDeletions[sessionID]; publishing {
				f.mu.Unlock()
				return syscall.EBUSY
			}
			f.publishingManagedDeletions[sessionID] = struct{}{}
			state := session.State()
			f.mu.Unlock()
			publishErr := publisher(state, cleaned)
			f.mu.Lock()
			delete(f.publishingManagedDeletions, sessionID)
			if f.paths[cleaned] != sessionID || f.sessions[sessionID] != session {
				f.mu.Unlock()
				return syscall.EAGAIN
			}
			if err := f.recordDeletionLocked(sessionID, cleaned, publishErr); err != nil {
				f.mu.Unlock()
				return errnoFor(err)
			}
			owner = f.owners[sessionID]
		}
		delete(f.sessions, sessionID)
		delete(f.owners, sessionID)
		delete(f.nativeFirst, sessionID)
		if f.namespaceStore != "" {
			n := f.cloneManagedNamespaceLocked()
			hideManagedName(&n, sessionID, cleaned)
			// The deletion publisher is already durable. A metadata-sync error
			// cannot authorize rediscovery of that deleted inode.
			if err := f.publishManagedNamespaceLocked(n); err != nil {
				f.managedNamespace = n
			}
		}
		for route, currentID := range f.paths {
			if currentID == sessionID {
				delete(f.paths, route)
				delete(f.pendingManagedUnlinks, route)
				f.bumpDirectoryGenerationLocked(path.Dir(route), time.Now())
			}
		}
		f.mu.Unlock()
		f.bumpNamespaceVersion()
		return errnoFor(owner.retire())
	}
	f.mu.Unlock()
	nativePath, ok := f.nativePath(cleaned)
	if !ok {
		return syscall.ENOENT
	}
	err := replacefile.Remove(nativePath)
	if err == nil {
		f.mu.Lock()
		f.detachHandlesLocked(cleaned)
		if f.managedNamespace.Native[cleaned] {
			n := f.cloneManagedNamespaceLocked()
			delete(n.Native, cleaned)
			// The file is gone, so this has succeeded. The mark of a missing file
			// means nothing, and the next change writes the list again.
			if err := f.publishManagedNamespaceLocked(n); err != nil {
				f.managedNamespace = n
			}
		}
		f.mu.Unlock()
		f.bumpNamespaceVersion()
	}
	return errnoFor(err)
}

func (f *Filesystem) Rmdir(name string) syscall.Errno {
	if !f.canonical {
		return syscall.EPERM
	}
	cleaned := cleanPath(name)
	if !nsroots.Contains(cleaned) {
		return syscall.EPERM
	}
	f.mu.RLock()
	for route := range f.paths {
		if path.Dir(route) == cleaned || strings.HasPrefix(route, cleaned+"/") {
			f.mu.RUnlock()
			return syscall.ENOTEMPTY
		}
	}
	for route := range f.notLoadedLocked() {
		if strings.HasPrefix(route, cleaned+"/") {
			f.mu.RUnlock()
			return syscall.ENOTEMPTY
		}
	}
	root := f.nativeRoot
	f.mu.RUnlock()
	if root == "" {
		return syscall.ENOENT
	}
	if err := os.Remove(nativePathFromRoot(root, cleaned)); err != nil {
		return errnoFor(err)
	}
	f.mu.Lock()
	delete(f.directories, cleaned)
	delete(f.directoryStates, cleaned)
	f.bumpDirectoryGenerationLocked(path.Dir(cleaned), time.Now())
	f.mu.Unlock()
	f.bumpNamespaceVersion()
	return 0
}

// SyncAll serves a volume sync. FSKit asks for one often (over a hundred a
// second while Codex works), so only handles that changed something since
// they were last synced are synced; the others have nothing to flush.
func (f *Filesystem) SyncAll() syscall.Errno {
	f.unsyncedMu.Lock()
	handles := make([]uint64, 0, len(f.unsynced))
	for handleID := range f.unsynced {
		handles = append(handles, handleID)
	}
	f.unsyncedMu.Unlock()
	for _, handleID := range handles {
		if errno := f.fsync(handleID, true); errno != 0 && errno != syscall.EBADF {
			return errno
		}
	}
	return 0
}

// detachHandlesLocked takes the name from the open handles of an ordinary file
// that has just lost it, so that nothing done to the next file of that name
// reaches them.
func (f *Filesystem) detachHandlesLocked(name string) {
	for _, handle := range f.handles {
		if handle.path == name && handle.nativePath != "" {
			handle.path, handle.nativePath = "", ""
		}
	}
}

// Readlink answers for a symbolic link among the ordinary files.
func (f *Filesystem) Readlink(name string) (string, syscall.Errno) {
	nativePath, ok := f.nativePath(cleanPath(name))
	if !ok {
		return "", syscall.EINVAL
	}
	target, err := os.Readlink(nativePath)
	return target, errnoFor(err)
}

// SyncDirectory makes the names in a folder survive a power cut.
func (f *Filesystem) SyncDirectory(name string) syscall.Errno {
	nativePath, ok := f.nativeMetadataPath(cleanPath(name))
	if !ok {
		return 0
	}
	directory, err := os.Open(nativePath)
	if errors.Is(err, os.ErrNotExist) {
		return 0 // it holds folded files only, whose names are kept in the store
	}
	if err != nil {
		return errnoFor(err)
	}
	return errnoFor(errors.Join(directory.Sync(), directory.Close()))
}

func (f *Filesystem) nativePathBusyLocked(name string) bool {
	nativePath := filepath.Clean(nativePathFromRoot(f.nativeRoot, name))
	for _, handle := range f.handles {
		if filepath.Clean(handle.nativePath) == nativePath {
			return true
		}
	}
	return false
}

func (f *Filesystem) sessionForPath(name string) (*vfs.Session, *sessionOwner, syscall.Errno) {
	cleaned := cleanPath(name)
	if f.canonical {
		f.mu.RLock()
		sessionID := f.paths[cleaned]
		session := f.sessions[sessionID]
		owner := f.owners[sessionID]
		_, publishingDeletion := f.publishingManagedDeletions[sessionID]
		_, deleted := f.deletedManagedSessions[sessionID]
		_, nativeFirst := f.nativeFirst[sessionID]
		root := f.nativeRoot
		_, retained := f.retained[cleaned]
		f.mu.RUnlock()
		if publishingDeletion {
			return nil, nil, syscall.EBUSY
		}
		if deleted {
			return nil, nil, syscall.ENOENT
		}
		if session == nil {
			return nil, nil, syscall.ENOENT
		}
		if nativeFirst && root != "" && !retained {
			// Once native authority has been durably acknowledged, an unavailable
			// native target must never fall back to writable managed state. Doing so
			// would create two append histories under one retirement generation.
			return nil, nil, syscall.ENOENT
		}
		return session, owner, 0
	}
	if cleaned == "/" || strings.Count(cleaned, "/") != 1 || !strings.HasSuffix(cleaned, ".jsonl") {
		return nil, nil, syscall.ENOENT
	}
	sessionID := strings.TrimSuffix(strings.TrimPrefix(cleaned, "/"), ".jsonl")
	return f.loadSessionForPath(sessionID)
}

// Session-load defaults. The budget matches the ten-second incident threshold:
// inside it a store transition self-heals silently, and only a failure that
// outlives it becomes a reported incident. The attempt cap and the one-second
// interval ceiling exist because the service's loader performs a full store
// discovery per attempt while holding its own lock; a short fixed interval
// would turn one stalled session into a discovery storm.
const (
	defaultSessionLoadBudget   = 10 * time.Second
	defaultSessionLoadInterval = 25 * time.Millisecond
	maximumSessionLoadInterval = time.Second
	maximumSessionLoadAttempts = 12
)

// loadSessionForPath retries only the unclassified load failure that Codex
// would otherwise observe as EIO. Classified outcomes keep their exact errno
// and are never retried, so a permanently missing or forbidden route still
// fails immediately.
func (f *Filesystem) loadSessionForPath(sessionID string) (*vfs.Session, *sessionOwner, syscall.Errno) {
	return f.loadSession(sessionID, false)
}

// loadSession loads a session that is already loaded only when asked to do it
// again, which moves it to the current packs.
func (f *Filesystem) loadSession(sessionID string, again bool) (*vfs.Session, *sessionOwner, syscall.Errno) {
	budget := f.loadRetryBudget
	if budget <= 0 {
		budget = defaultSessionLoadBudget
	}
	interval := f.loadRetryInterval
	if interval <= 0 {
		interval = defaultSessionLoadInterval
	}
	sleep := f.loadRetrySleep
	if sleep == nil {
		sleep = time.Sleep
	}
	started := time.Now()
	attempts := 0
	for {
		session, owner, errno := f.loadSessionOnce(sessionID, again)
		attempts++
		if errno != syscall.EIO {
			if attempts > 1 {
				f.recordSessionLoad("session_load_recovered", sessionID, attempts, time.Since(started), errno)
			}
			return session, owner, errno
		}
		if attempts == 1 {
			f.recordSessionLoad("session_load_deferred", sessionID, attempts, 0, errno)
		}
		remaining := budget - time.Since(started)
		if remaining <= 0 || attempts >= maximumSessionLoadAttempts {
			f.recordSessionLoad("session_load_failed", sessionID, attempts, time.Since(started), errno)
			return nil, nil, errno
		}
		interval = min(interval, remaining)
		sleep(interval)
		interval = min(interval*2, maximumSessionLoadInterval)
	}
}

// recordSessionLoad reports the session, attempt count, and elapsed time, which
// is what makes a client-visible I/O error correlatable with the store
// transition that caused it. The service stamps its log at the writer, so no
// timestamp is added here.
func (f *Filesystem) recordSessionLoad(event string, sessionID string, attempts int, elapsed time.Duration, errno syscall.Errno) {
	f.mu.RLock()
	recorder := f.loadRecorder
	f.mu.RUnlock()
	if recorder == nil {
		return
	}
	recorder(fmt.Sprintf("event=%s session=%s attempts=%d elapsed_ms=%d errno=%d",
		event, sessionID, attempts, elapsed.Milliseconds(), int(errno)))
}

// SetSessionLoadRecorder installs the session-load incident recorder.
func (f *Filesystem) SetSessionLoadRecorder(recorder func(string)) {
	f.mu.Lock()
	f.loadRecorder = recorder
	f.mu.Unlock()
}

// loadSessionOnce performs exactly one load attempt. It never holds the global
// load mutex across a wait, so one session stalled inside a store transition
// cannot block first access to every other session.
func (f *Filesystem) loadSessionOnce(sessionID string, again bool) (*vfs.Session, *sessionOwner, syscall.Errno) {
	f.mu.RLock()
	session := f.sessions[sessionID]
	owner := f.owners[sessionID]
	loader := f.loader
	f.mu.RUnlock()
	if session != nil && !again {
		return session, owner, 0
	}
	if loader == nil {
		return nil, nil, syscall.ENOENT
	}
	f.loadMu.Lock()
	defer f.loadMu.Unlock()
	f.mu.RLock()
	session = f.sessions[sessionID]
	owner = f.owners[sessionID]
	loader = f.loader
	f.mu.RUnlock()
	if session != nil && !again {
		return session, owner, 0
	}
	if loader == nil {
		return nil, nil, syscall.ENOENT
	}
	loaded, closer, err := loader(sessionID)
	if err != nil {
		return nil, nil, errnoFor(err)
	}
	if loaded == nil {
		_ = newSessionOwner(nil, closer).retire()
		return nil, nil, syscall.EIO
	}
	loadedOwner := newSessionOwner(loaded, closer)
	f.mu.Lock()
	previous, err := f.putSessionLocked(sessionID, loaded, loadedOwner)
	session, owner = f.sessions[sessionID], f.owners[sessionID]
	f.mu.Unlock()
	if err := errors.Join(err, previous.retire()); err != nil {
		return nil, nil, errnoFor(err)
	}
	return session, owner, 0
}

func (f *Filesystem) acquireSessionForPath(name string) (*vfs.Session, *sessionOwner, syscall.Errno) {
	for attempt := 0; attempt < 4; attempt++ {
		session, owner, errno := f.sessionForPath(name)
		if errno != 0 {
			return nil, nil, errno
		}
		if owner != nil && owner.acquire() {
			return session, owner, 0
		}
	}
	return nil, nil, syscall.EAGAIN
}

func safeSessionID(sessionID string) bool {
	return sessionID != "" && !strings.ContainsAny(sessionID, "/\\\x00")
}

func fskitOpenUnlinkPath(name string) bool {
	base := path.Base(name)
	return canonicalNamespacePath(name) && strings.HasPrefix(base, ".nfs.") && len(base) > len(".nfs.")
}

func canonicalNamespacePath(name string) bool {
	return name == "/" || nsroots.Is(name) || nsroots.Contains(name)
}

func moveAppleDoubleSidecar(root string, oldPath string, newPath string) error {
	if root == "" || oldPath == "" || newPath == "" || !namespaceFilePath(oldPath) || !namespaceFilePath(newPath) {
		return nil
	}
	oldSidecar := filepath.Join(nativePathFromRoot(root, path.Dir(oldPath)), "._"+path.Base(oldPath))
	newSidecar := filepath.Join(nativePathFromRoot(root, path.Dir(newPath)), "._"+path.Base(newPath))
	if _, err := os.Lstat(oldSidecar); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return os.Rename(oldSidecar, newSidecar)
}

func managedXattrCarrier(root string, name string) string {
	digest := sha256.Sum256([]byte(cleanPath(name)))
	return filepath.Join(root, ".codexfold-xattrs", hex.EncodeToString(digest[:]))
}

func moveManagedMetadata(root string, oldPath string, newPath string) error {
	if err := moveAppleDoubleSidecar(root, oldPath, newPath); err != nil {
		return err
	}
	return moveManagedXattrCarrier(root, oldPath, newPath)
}

func moveManagedXattrCarrier(root string, oldPath string, newPath string) error {
	if root == "" || !namespaceFilePath(oldPath) || !namespaceFilePath(newPath) {
		return nil
	}
	oldCarrier := managedXattrCarrier(root, oldPath)
	newCarrier := managedXattrCarrier(root, newPath)
	if _, err := os.Lstat(oldCarrier); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return os.Rename(oldCarrier, newCarrier)
}

func (f *Filesystem) ensureDirectoryChainLocked(directory string) {
	chain := make([]string, 0, strings.Count(directory, "/"))
	for directory != "." && directory != "/" && directory != "" {
		chain = append(chain, directory)
		directory = path.Dir(directory)
	}
	f.directories["/"] = struct{}{}
	f.ensureDirectoryStateLocked("/", time.Now())
	now := time.Now()
	for index := len(chain) - 1; index >= 0; index-- {
		current := chain[index]
		if _, exists := f.directories[current]; exists {
			f.ensureDirectoryStateLocked(current, now)
			continue
		}
		f.directories[current] = struct{}{}
		f.ensureDirectoryStateLocked(current, now)
		f.bumpDirectoryGenerationLocked(path.Dir(current), now)
	}
}

func (f *Filesystem) handle(handleID uint64) (*fileHandle, syscall.Errno) {
	f.mu.RLock()
	handle := f.handles[handleID]
	f.mu.RUnlock()
	if handle == nil {
		return nil, syscall.EBADF
	}
	return handle, 0
}

func (f *Filesystem) lockHandle(handleID uint64) (*fileHandle, syscall.Errno) {
	handle, errno := f.handle(handleID)
	if errno == 0 {
		handle.lock()
	}
	return handle, errno
}

func (f *Filesystem) HandlePath(handleID uint64) (string, syscall.Errno) {
	f.mu.RLock()
	handle := f.handles[handleID]
	if handle == nil {
		f.mu.RUnlock()
		return "", syscall.EBADF
	}
	name := handle.path
	f.mu.RUnlock()
	return name, 0
}

func (f *Filesystem) nativePath(name string) (string, bool) {
	f.mu.RLock()
	root := f.nativeRoot
	_, retained := f.retained[name]
	if f.managedNamespace.Native[name] {
		retained = false
	}
	_, pendingRename := f.managedNamespace.Cleanup[name]
	f.mu.RUnlock()
	if !f.canonical || root == "" || retained || pendingRename || name == "" || name == "/" || !canonicalNamespacePath(name) {
		return "", false
	}
	return nativePathFromRoot(root, name), true
}

func (f *Filesystem) nativeMetadataPath(name string) (string, bool) {
	f.mu.RLock()
	root := f.nativeRoot
	f.mu.RUnlock()
	if !f.canonical || root == "" || !canonicalNamespacePath(name) {
		return "", false
	}
	if name == "/" {
		return root, true
	}
	return nativePathFromRoot(root, name), true
}

func (f *Filesystem) metadataPath(name string) (string, bool, syscall.Errno) {
	cleaned := cleanPath(name)
	if session, _, errno := f.sessionForPath(cleaned); errno == 0 {
		return session.MetadataPath(), true, 0
	}
	if nativePath, ok := f.nativeMetadataPath(cleaned); ok {
		if _, err := os.Lstat(nativePath); err != nil {
			return "", false, errnoFor(err)
		}
		return nativePath, false, 0
	}
	return "", false, syscall.ENOENT
}

func (f *Filesystem) xattrPath(name string, create bool) (string, bool, syscall.Errno) {
	cleaned := cleanPath(name)
	if _, _, errno := f.sessionForPath(cleaned); errno == 0 {
		f.mu.RLock()
		root := f.nativeRoot
		f.mu.RUnlock()
		if root == "" {
			return "", true, syscall.ENOTSUP
		}
		carrier := managedXattrCarrier(root, cleaned)
		if create {
			if err := os.MkdirAll(filepath.Dir(carrier), 0o700); err != nil {
				return "", true, errnoFor(err)
			}
			file, err := os.OpenFile(carrier, os.O_CREATE|os.O_RDWR, 0o600)
			if err != nil {
				return "", true, errnoFor(err)
			}
			if err := file.Close(); err != nil {
				return "", true, errnoFor(err)
			}
		}
		return carrier, true, 0
	}
	if nativePath, ok := f.nativeMetadataPath(cleaned); ok {
		if _, err := os.Lstat(nativePath); err != nil {
			return "", false, errnoFor(err)
		}
		return nativePath, false, 0
	}
	return "", false, syscall.ENOENT
}

func (f *Filesystem) registerRetainedPathLocked(sessionID string, session *vfs.Session) {
	for retained, currentID := range f.retained {
		if currentID == sessionID {
			delete(f.retained, retained)
		}
	}
	if f.nativeRoot == "" || session == nil {
		return
	}
	snapshot := filepath.Clean(session.State().NativeSnapshot.Path)
	relative, err := filepath.Rel(f.nativeRoot, snapshot)
	if err != nil || relative == "." || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return
	}
	retained := cleanPath(filepath.ToSlash(relative))
	if namespaceFilePath(retained) {
		f.retained[retained] = sessionID
	}
}

func nativePathFromRoot(root string, name string) string {
	return filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(name, "/")))
}

func cleanPath(name string) string {
	if name == "" || strings.ContainsRune(name, '\x00') || strings.Contains(name, "..") {
		return ""
	}
	return path.Clean("/" + strings.TrimPrefix(name, "/"))
}

var benchSeen sync.Map

// errnoFor says on this branch where a full disk came from.
func errnoFor(err error) syscall.Errno {
	errno := plainErrnoFor(err)
	if errno == syscall.ENOSPC {
		text := regexp.MustCompile(`[0-9a-f]{6,}|[0-9]+`).ReplaceAllString(err.Error(), "#")
		var callers [14]uintptr
		frames := runtime.CallersFrames(callers[:runtime.Callers(2, callers[:])])
		names := ""
		for {
			frame, more := frames.Next()
			names += " < " + filepath.Base(frame.Function)
			if !more {
				break
			}
		}
		count, _ := benchSeen.LoadOrStore(text+names, new(atomic.Int64))
		if n := count.(*atomic.Int64).Add(1); n <= 3 || n == 100 {
			fmt.Fprintf(os.Stderr, "%s BENCH full, time %d: %s%s\n", time.Now().UTC().Format("15:04:05.000"), n, err, names)
		}
	}
	return errno
}

func plainErrnoFor(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	switch {
	case errors.Is(err, storage.ErrBudgetExceeded):
		return syscall.ENOSPC
	case errors.Is(err, vfs.ErrWriterBusy):
		return syscall.EBUSY
	case errors.Is(err, vfs.ErrSessionRecoveryDeferred):
		return syscall.EBUSY
	case errors.Is(err, vfs.ErrSessionDeletionBusy):
		return syscall.EBUSY
	case errors.Is(err, os.ErrNotExist):
		return syscall.ENOENT
	case errors.Is(err, os.ErrPermission):
		return syscall.EACCES
	case errors.Is(err, context.Canceled):
		return syscall.EINTR
	default:
		return syscall.EIO
	}
}

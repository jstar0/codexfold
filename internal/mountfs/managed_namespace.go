package mountfs

// Managed file names are independent of Codex's thread index. In particular,
// renaming a rollout to a backup must not cause the index poll to resurrect it.
// This small durable namespace also gives replacement files their own identity:
// old descriptors and backups continue to reference the old managed session.
import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/dirsync"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/nativezst"
	"github.com/jstar0/codexfold/internal/nsroots"
	"github.com/jstar0/codexfold/internal/replacefile"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

type managedName struct {
	Path    string `json:"path"` // empty means unlinked/replaced, never rediscover
	Origin  string `json:"origin"`
	Pending bool   `json:"pending,omitempty"`
	// Last is the final non-empty Path of a hidden entry. Deletion authority is
	// published for that path; Origin may name where the file was first seen.
	Last string `json:"last,omitempty"`
	// Removed says that a program deleted the file at Last and the store may not
	// have a record of it yet. Until it has, this keeps an original that is still
	// at Last out of sight.
	Removed bool `json:"removed,omitempty"`
}

// RouteConflict records a legacy managed state whose route could not be
// proven when routes stopped coming from Codex metadata. It is neither mounted
// nor deleted until an operator names a free route for it.
type RouteConflict struct {
	Candidates []string `json:"candidates"`
	Reason     string   `json:"reason"`
	DetectedAt string   `json:"detected_at"`
}

type nativeRenameCleanup struct {
	ObjectID string `json:"object_id"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"mod_time_ns"`
	// SHA256 identifies the content where the platform has no file object id
	// (Windows). Without one of the two, a replay never removes anything.
	SHA256 string `json:"sha256,omitempty"`
}

// errNativeCleanupNotApplicable means the file at a cleanup's path is not the
// recorded one any more; it is never removed.
var errNativeCleanupNotApplicable = errors.New("native file is not the one recorded for cleanup")

// newNativeCleanup records the exact native file a cleanup may remove. Where
// the platform exposes no object id, the content hash stands in for it, so a
// different file of the same size and mtime is never removed on replay.
func newNativeCleanup(path string, info os.FileInfo, knownSHA256 string) (nativeRenameCleanup, error) {
	cleanup := nativeRenameCleanup{ObjectID: fileObjectIdentity(info), Size: info.Size(), ModTime: info.ModTime().UnixNano()}
	if cleanup.ObjectID == "" {
		if knownSHA256 == "" {
			digest, err := hashNativeFile(path)
			if err != nil {
				return nativeRenameCleanup{}, err
			}
			knownSHA256 = digest
		}
		cleanup.SHA256 = knownSHA256
	}
	return cleanup, nil
}

func hashNativeFile(path string) (string, error) {
	file, err := replacefile.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// managedNamespaceVersion 2 adds Last, Unresolved and Complete. Version 1 is
// read and upgraded on the next publish.
const managedNamespaceVersion = 2

type managedNamespace struct {
	Version int                            `json:"version"`
	Names   map[string]managedName         `json:"names"`
	Cleanup map[string]nativeRenameCleanup `json:"cleanup,omitempty"`
	Native  map[string]bool                `json:"native,omitempty"`
	Move    *nativeRenameIntent            `json:"move,omitempty"`
	// Unresolved holds legacy states that have no provable route. They are
	// never in Names at the same time.
	Unresolved map[string]RouteConflict `json:"unresolved,omitempty"`
	// Complete means every live managed state is in Names or Unresolved, so a
	// state without either is an error rather than a legacy session.
	Complete bool `json:"complete,omitempty"`
}

type nativeRenameIntent struct {
	Source    string `json:"source"`
	Target    string `json:"target"`
	ObjectID  string `json:"object_id"`
	Displaced string `json:"displaced,omitempty"`
	// SHA256 identifies the moved file where there is no object id.
	SHA256 string `json:"sha256,omitempty"`
}

func namespaceFilePath(name string) bool {
	return cleanPath(name) == name && nsroots.Contains(name)
}

func readManagedNamespace(store string) (managedNamespace, error) {
	n := newManagedNamespace()
	data, err := replacefile.Read(filepath.Join(store, "fs", "namespace.json"))
	if errors.Is(err, os.ErrNotExist) {
		return n, nil
	}
	if err != nil {
		return n, err
	}
	if err := json.Unmarshal(data, &n); err != nil {
		return n, fmt.Errorf("decode managed names: %w", err)
	}
	if (n.Version != 1 && n.Version != managedNamespaceVersion) || n.Names == nil {
		return n, errors.New("invalid managed namespace")
	}
	n.Version = managedNamespaceVersion
	paths := make(map[string]string)
	for id, name := range n.Names {
		if !safeSessionID(id) || !namespaceFilePath(name.Origin) || (name.Path != "" && !namespaceFilePath(name.Path)) ||
			(name.Last != "" && !namespaceFilePath(name.Last)) {
			return n, errors.New("unsafe managed namespace entry")
		}
		if name.Path != "" {
			if previous := paths[name.Path]; previous != "" {
				return n, errors.New("duplicate managed namespace path")
			}
			paths[name.Path] = id
		}
	}
	for name, cleanup := range n.Cleanup {
		// ObjectID is empty where the platform exposes no file object id
		// (Windows); replay then still requires the exact size and mtime.
		if !namespaceFilePath(name) || cleanup.Size < 0 {
			return n, errors.New("unsafe native rename cleanup")
		}
	}
	if n.Cleanup == nil {
		n.Cleanup = make(map[string]nativeRenameCleanup)
	}
	if n.Native == nil {
		n.Native = make(map[string]bool)
	}
	for name := range n.Native {
		if !namespaceFilePath(name) {
			return n, errors.New("unsafe native replacement path")
		}
	}
	if n.Move != nil && (!namespaceFilePath(n.Move.Source) || !namespaceFilePath(n.Move.Target)) {
		return n, errors.New("unsafe native rename intent")
	}
	if n.Unresolved == nil {
		n.Unresolved = make(map[string]RouteConflict)
	}
	for id, conflict := range n.Unresolved {
		if !safeSessionID(id) {
			return n, errors.New("unsafe unresolved managed route")
		}
		if _, named := n.Names[id]; named {
			return n, errors.New("managed session is both named and unresolved")
		}
		for _, candidate := range conflict.Candidates {
			if candidate != "" && !namespaceFilePath(candidate) {
				return n, errors.New("unsafe unresolved managed route candidate")
			}
		}
	}
	return n, nil
}

func newManagedNamespace() managedNamespace {
	return managedNamespace{
		Version:    managedNamespaceVersion,
		Names:      make(map[string]managedName),
		Cleanup:    make(map[string]nativeRenameCleanup),
		Native:     make(map[string]bool),
		Unresolved: make(map[string]RouteConflict),
	}
}

// hideManagedName marks id unlinked or displaced at path. A legacy session
// that never had an entry gets one, so a restart does not depend on the
// deletion tombstone alone to keep the path hidden.
func hideManagedName(n *managedNamespace, id, path string) {
	entry, ok := n.Names[id]
	if !ok {
		entry = managedName{Origin: path}
	}
	if entry.Origin == "" {
		entry.Origin = path
	}
	if entry.Path != "" {
		entry.Last = entry.Path
	} else if entry.Last == "" {
		entry.Last = path
	}
	entry.Path = ""
	entry.Pending = false
	n.Names[id] = entry
}

// hiddenRoute is the path deletion authority is published for.
func (m managedName) hiddenRoute() string {
	if m.Last != "" {
		return m.Last
	}
	return m.Origin
}

// ManagedNamespaceRoutes includes empty entries so callers can distinguish a
// deliberately hidden file from a session whose route has not been discovered.
func ManagedNamespaceRoutes(store string) (map[string]string, error) {
	n, err := readManagedNamespace(store)
	if err != nil {
		return nil, err
	}
	routes := make(map[string]string, len(n.Names))
	for id, name := range n.Names {
		routes[id] = name.Path
	}
	return routes, nil
}

// ManagedNamespacePaths includes native replacements awaiting background fold.
// Their logical Codex ID must not be enrolled again under a different inode.
func ManagedNamespacePaths(store string) (map[string]bool, error) {
	n, err := readManagedNamespace(store)
	if err != nil {
		return nil, err
	}
	paths := make(map[string]bool)
	for _, entry := range n.Names {
		if entry.Path != "" {
			paths[entry.Path] = true
		}
	}
	for name := range n.Native {
		paths[name] = true
	}
	return paths, nil
}

func (f *Filesystem) SetManagedStore(store string) error {
	if !filepath.IsAbs(store) {
		return errors.New("absolute managed store is required")
	}
	n, err := readManagedNamespace(store)
	if err != nil {
		return err
	}
	upgraded := upgradeHiddenEntries(store, &n)
	f.mu.Lock()
	f.namespaceStore, f.managedNamespace = filepath.Clean(store), n
	f.findNamespaceSpareLocked()
	defer f.dropNamespaceSpare()
	if upgraded {
		if err := f.publishManagedNamespaceLocked(n); err != nil {
			f.mu.Unlock()
			return err
		}
	}
	if n.Move != nil {
		source, sourceErr := os.Lstat(nativePathFromRoot(f.nativeRoot, n.Move.Source))
		target, targetErr := os.Lstat(nativePathFromRoot(f.nativeRoot, n.Move.Target))
		if n.Move.ObjectID == "" {
			// No object ids on this platform: the source still being there
			// means the rename never happened; a target counts as the moved
			// file only if it holds the recorded content.
			matches := func(route string, statErr error) bool {
				if statErr != nil || n.Move.SHA256 == "" {
					return false
				}
				digest, err := hashNativeFile(nativePathFromRoot(f.nativeRoot, route))
				return err == nil && digest == n.Move.SHA256
			}
			sourceMatches, targetMatches := matches(n.Move.Source, sourceErr), matches(n.Move.Target, targetErr)
			switch {
			case sourceMatches:
				n.Move = nil
			case targetMatches:
				applyNativeRename(&n, false)
			case n.Move.SHA256 == "" && sourceErr == nil:
				// An intent written before content hashes were recorded: the
				// source still being there means the rename never happened.
				n.Move = nil
			default:
				f.mu.Unlock()
				return errors.New("native rename recovery cannot identify source or target; both preserved")
			}
		} else if targetErr == nil && fileObjectIdentity(target) == n.Move.ObjectID {
			applyNativeRename(&n, sourceErr == nil && fileObjectIdentity(source) == n.Move.ObjectID)
		} else if sourceErr == nil && fileObjectIdentity(source) == n.Move.ObjectID {
			n.Move = nil
		} else {
			f.mu.Unlock()
			return errors.New("native rename recovery cannot identify source or target; both preserved")
		}
		if err := f.publishManagedNamespaceLocked(n); err != nil {
			f.mu.Unlock()
			return err
		}
	}
	// No reservation from an earlier daemon process can still be preparing.
	// A reservation never had a route, so no client ever saw it and its native
	// file was never removed. It stays Pending, so no cleaner mistakes it for a
	// deletion, until the daemon discards what it prepared at startup
	// (StalePendingReservations). A Pending flag on an entry that has a route
	// is not a reservation and is simply cleared.
	f.stalePending = f.stalePending[:0]
	for id, entry := range n.Names {
		if !entry.Pending {
			continue
		}
		if entry.Path == "" {
			f.stalePending = append(f.stalePending, id)
			continue
		}
		entry.Pending = false
		n.Names[id] = entry
	}
	f.managedNamespace = n
	for id, entry := range n.Names {
		if entry.Removed && entry.Path == "" {
			f.retained[entry.hiddenRoute()] = id
		}
		if entry.Path != "" {
			f.ensureDirectoryChainLocked(path.Dir(entry.Path))
		}
	}
	// A committed rename may have crashed before unlinking its old native
	// temporary. Only the exact unchanged source inode may be removed on replay.
	// A cleanup that cannot run now (an open handle on Windows) stays for the
	// background retry; one whose file is no longer the recorded one is
	// dropped and the file kept. Neither stops the daemon from starting.
	remaining := make(map[string]nativeRenameCleanup)
	// A native file is removed only once the namespace that names its
	// managed replacement is known to be on disk.
	durable := len(n.Cleanup) == 0 || f.syncNamespaceDirectoryLocked() == nil
	for name, cleanup := range n.Cleanup {
		if !durable {
			remaining[name] = cleanup
			continue
		}
		if err := f.cleanupRenamedNativeLocked(name, cleanup); err != nil && !errors.Is(err, errNativeCleanupNotApplicable) {
			remaining[name] = cleanup
		}
	}
	if len(remaining) != len(n.Cleanup) {
		// On a full disk the list keeps these, and the background retry finds
		// that nothing is left to do for them.
		n.Cleanup = remaining
		_ = f.publishManagedNamespaceLocked(n)
	}
	f.mu.Unlock()
	return nil
}

// findNamespaceSpareLocked looks for lists that were written and not used,
// because the service was killed. The first list that starting has to write goes
// over one of them: on a full disk there is no room for another.
func (f *Filesystem) findNamespaceSpareLocked() {
	f.namespaceSpare = ""
	directory := filepath.Join(f.namespaceStore, "fs")
	left, _ := filepath.Glob(filepath.Join(directory, ".namespace-*.tmp"))
	for _, name := range left {
		// The list in use can have a second name here.
		if f.namespaceSpare == "" && !strings.HasSuffix(name, namespaceKept) && !sameFiles(name, filepath.Join(directory, "namespace.json")) {
			f.namespaceSpare = name
			continue
		}
		_ = os.Remove(name)
	}
}

func (f *Filesystem) dropNamespaceSpare() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.namespaceSpare != "" {
		_ = os.Remove(f.namespaceSpare)
		f.namespaceSpare = ""
	}
}

func sameFiles(one, other string) bool {
	first, err := os.Lstat(one)
	if err != nil {
		return false
	}
	second, err := os.Lstat(other)
	return err == nil && os.SameFile(first, second)
}

// upgradeHiddenEntries gives version-1 hidden entries the path their deletion
// authority names: the tombstone route, else the last mount acknowledgement,
// else Origin. It reports whether anything changed.
func upgradeHiddenEntries(store string, n *managedNamespace) bool {
	changed := false
	for id, entry := range n.Names {
		if entry.Path != "" || entry.Last != "" || entry.Pending {
			continue
		}
		last := entry.Origin
		if deletion, err := vfs.LoadSessionDeletion(store, id); err == nil && namespaceFilePath(deletion.Route) {
			last = deletion.Route
		} else if route := acknowledgedMountRoute(store, id); route != "" {
			last = route
		}
		entry.Last = last
		n.Names[id] = entry
		changed = true
	}
	return changed
}

// acknowledgedMountRoute reads <store>/fs/sessions/<id>/mounted.json, the
// route the daemon last published for id. It is evidence, not authority.
func acknowledgedMountRoute(store, id string) string {
	path := filepath.Join(store, "fs", "sessions", id, "mounted.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var ack struct {
		Route string `json:"route"`
	}
	if json.Unmarshal(data, &ack) != nil || !namespaceFilePath(ack.Route) {
		return ""
	}
	return ack.Route
}

// SetPreparedDiscard installs how a background fold that gives up removes
// what its preparation created (state, snapshot, manifest). Without it, the
// reservation is left as a hidden entry for the deletion protocol to purge.
func (f *Filesystem) SetPreparedDiscard(discard func(id string) error) {
	f.mu.Lock()
	f.preparedDiscard = discard
	f.mu.Unlock()
}

// releasePreparedLocked gives up a background fold. What was prepared for it
// has to go at once: its snapshot is a hard link to the file that people go on
// using, so it changes with that file and soon no longer matches its record.
func (f *Filesystem) releasePreparedLocked(id, origin string, owner *sessionOwner) error {
	if f.preparedDiscard == nil {
		retireErr := owner.retire()
		n := f.cloneManagedNamespaceLocked()
		n.Names[id] = managedName{Origin: origin}
		return errors.Join(retireErr, f.publishManagedNamespaceLocked(n))
	}
	return f.abandonReservationLocked(id, owner, f.preparedDiscard, nil)
}

// SetFoldPaused installs a check consulted under the namespace lock just
// before a background fold publishes; while it reports true nothing new is
// folded (restore-all turns everything back into ordinary files).
func (f *Filesystem) SetFoldPaused(paused func() bool) {
	f.mu.Lock()
	f.foldPaused = paused
	f.mu.Unlock()
}

// ForgetManagedName removes id from the namespace once the managed object has
// reached a terminal state (retired to native, purged, or an aborted
// enrollment). A retired path must not stay "managed": it would block
// re-enrollment and could later collide with a new entry for the same path.
func (f *Filesystem) ForgetManagedName(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, named := f.managedNamespace.Names[id]
	_, unresolved := f.managedNamespace.Unresolved[id]
	if !named && !unresolved {
		return nil
	}
	n := f.cloneManagedNamespaceLocked()
	delete(n.Names, id)
	delete(n.Unresolved, id)
	return f.publishManagedNamespaceLocked(n)
}

// ManagedNamespaceSnapshot is the daemon's current route authority: named
// routes (an empty route means hidden), unresolved legacy states, and whether
// every live state has been accounted for.
type ManagedNamespaceSnapshot struct {
	Routes     map[string]string
	Unresolved map[string]RouteConflict
	Complete   bool
	// Native work still owned by the namespace: replacements awaiting a
	// fold, native files awaiting removal, and an unfinished rename.
	NativeReplacements int
	Cleanups           int
	Moving             bool
}

// HasManagedFiles reports whether any folded file has a name.
func (f *Filesystem) HasManagedFiles() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, entry := range f.managedNamespace.Names {
		if entry.Path != "" {
			return true
		}
	}
	return false
}

func (f *Filesystem) ManagedNamespaceSnapshot() ManagedNamespaceSnapshot {
	f.mu.RLock()
	defer f.mu.RUnlock()
	snapshot := ManagedNamespaceSnapshot{
		Routes:     make(map[string]string, len(f.managedNamespace.Names)),
		Unresolved: make(map[string]RouteConflict, len(f.managedNamespace.Unresolved)),
		Complete:   f.managedNamespace.Complete,

		NativeReplacements: len(f.managedNamespace.Native),
		Cleanups:           len(f.managedNamespace.Cleanup),
		Moving:             f.managedNamespace.Move != nil,
	}
	for id, entry := range f.managedNamespace.Names {
		snapshot.Routes[id] = entry.Path
	}
	for id, conflict := range f.managedNamespace.Unresolved {
		snapshot.Unresolved[id] = conflict
	}
	return snapshot
}

// ManagedNamespaceSnapshotFromStore reads the same snapshot from disk for
// processes that are not the daemon (read-only use).
func ManagedNamespaceSnapshotFromStore(store string) (ManagedNamespaceSnapshot, error) {
	n, err := readManagedNamespace(store)
	if err != nil {
		return ManagedNamespaceSnapshot{}, err
	}
	snapshot := ManagedNamespaceSnapshot{Routes: make(map[string]string, len(n.Names)), Unresolved: n.Unresolved, Complete: n.Complete,
		NativeReplacements: len(n.Native), Cleanups: len(n.Cleanup), Moving: n.Move != nil}
	for id, entry := range n.Names {
		snapshot.Routes[id] = entry.Path
	}
	return snapshot, nil
}

// PublishRouteBackfill names legacy managed states that have no entry yet.
// Entries that appeared since the caller planned (a rename, an unlink) win;
// a route already claimed by another entry turns the decision into a conflict.
// complete is recorded only together with these decisions.
func (f *Filesystem) PublishRouteBackfill(named map[string]string, unresolved map[string]RouteConflict, complete bool) error {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	n := f.cloneManagedNamespaceLocked()
	claimed := make(map[string]string, len(n.Names))
	for id, entry := range n.Names {
		if entry.Path != "" {
			claimed[entry.Path] = id
		}
	}
	changed := false
	for id, route := range named {
		if _, exists := n.Names[id]; exists {
			continue
		}
		if _, exists := n.Unresolved[id]; exists {
			continue
		}
		if !namespaceFilePath(route) {
			return fmt.Errorf("unsafe backfill route for %s", id)
		}
		if owner, taken := claimed[route]; taken && owner != id {
			n.Unresolved[id] = RouteConflict{Candidates: []string{route}, Reason: "route is already claimed by " + owner, DetectedAt: time.Now().UTC().Format(time.RFC3339)}
			changed = true
			continue
		}
		// Re-check under the locks what the plan saw: a native file created
		// since then must stay visible. A path that cannot be inspected right
		// now is decided at a later reload, and the backfill is not complete.
		reason, inspectErr := f.routeOccupiedLocked(route)
		if inspectErr != nil {
			complete = false
			continue
		}
		if reason != "" {
			n.Unresolved[id] = RouteConflict{Candidates: []string{route}, Reason: reason, DetectedAt: time.Now().UTC().Format(time.RFC3339)}
			changed = true
			continue
		}
		n.Names[id] = managedName{Path: route, Origin: route}
		claimed[route] = id
		changed = true
	}
	for id, conflict := range unresolved {
		if _, exists := n.Names[id]; exists {
			continue
		}
		n.Unresolved[id] = conflict
		changed = true
	}
	if complete && !n.Complete {
		n.Complete = true
		changed = true
	}
	if !changed {
		return nil
	}
	return f.publishManagedNamespaceLocked(n)
}

// ResolveManagedRoute names an unresolved state at route, which must be free:
// no native file and no other entry. The daemon applies it at the next reload.
func (f *Filesystem) ResolveManagedRoute(id, route string) error {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.managedNamespace.Unresolved[id]; !ok {
		return fmt.Errorf("managed session %s has no unresolved route", id)
	}
	if !namespaceFilePath(route) {
		return errors.New("unsafe managed route")
	}
	for other, entry := range f.managedNamespace.Names {
		if (entry.Path == route || entry.Pending && entry.Origin == route) && other != id {
			return fmt.Errorf("route %s is already used by %s", route, other)
		}
	}
	if reason, err := f.routeOccupiedLocked(route); err != nil {
		return err
	} else if reason != "" {
		return fmt.Errorf("route %s is not free: %s", route, reason)
	}
	n := f.cloneManagedNamespaceLocked()
	delete(n.Unresolved, id)
	n.Names[id] = managedName{Path: route, Origin: route}
	return f.publishManagedNamespaceLocked(n)
}

// routeOccupiedLocked explains why route cannot take a managed file now.
func (f *Filesystem) routeOccupiedLocked(route string) (string, error) {
	if f.paths[route] != "" {
		return "another managed file is mounted there", nil
	}
	if f.managedNamespace.Native[route] {
		return "a native replacement is waiting there", nil
	}
	if _, pending := f.managedNamespace.Cleanup[route]; pending {
		return "a native cleanup is pending there", nil
	}
	if move := f.managedNamespace.Move; move != nil && (move.Source == route || move.Target == route) {
		return "a native rename involves it", nil
	}
	if f.nativeRoot != "" {
		if _, err := os.Lstat(nativePathFromRoot(f.nativeRoot, route)); err == nil {
			return "a native file exists there", nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("inspect native path for %s: %w", route, err)
		}
	}
	return "", nil
}

func (f *Filesystem) namespaceRouteLocked(id, fallback string) (string, bool) {
	if name, ok := f.managedNamespace.Names[id]; ok {
		return name.Path, name.Path != ""
	}
	return fallback, true
}

func (f *Filesystem) namespaceReplacementTargetLocked(name string) bool {
	for _, entry := range f.managedNamespace.Names {
		if entry.Origin == name {
			return true
		}
	}
	return false
}

func (f *Filesystem) cloneManagedNamespaceLocked() managedNamespace {
	n := newManagedNamespace()
	n.Move, n.Complete = f.managedNamespace.Move, f.managedNamespace.Complete
	for id, conflict := range f.managedNamespace.Unresolved {
		n.Unresolved[id] = conflict
	}
	for id, name := range f.managedNamespace.Names {
		n.Names[id] = name
	}
	for name, cleanup := range f.managedNamespace.Cleanup {
		n.Cleanup[name] = cleanup
	}
	for name, value := range f.managedNamespace.Native {
		n.Native[name] = value
	}
	return n
}

// syncNamespaceDirectoryLocked makes the current namespace file durable.
func (f *Filesystem) syncNamespaceDirectoryLocked() error {
	if f.namespaceStore == "" {
		return errors.New("no managed store")
	}
	dir, err := os.Open(filepath.Join(f.namespaceStore, "fs"))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dirsync.Sync(dir)
}

func (f *Filesystem) publishManagedNamespaceLocked(n managedNamespace) error {
	if f.namespaceStore == "" {
		return errors.New("managed file rename requires a configured store")
	}
	written, err := f.writeManagedNamespaceLocked(n)
	if err != nil {
		return err
	}
	defer os.Remove(written)
	return f.placeManagedNamespaceLocked(n, written)
}

var writeNamespaceData = (*os.File).Write

// writeManagedNamespaceLocked writes the list beside the current one.
func (f *Filesystem) writeManagedNamespaceLocked(n managedNamespace) (written string, err error) {
	n.Version = managedNamespaceVersion
	data, err := json.MarshalIndent(n, "", "  ")
	if err != nil {
		return "", err
	}
	data = append(data, '\n')
	temporary, err := f.newNamespaceFileLocked()
	if err != nil {
		return "", err
	}
	_, err = writeNamespaceData(temporary, data)
	if err == nil {
		err = temporary.Truncate(int64(len(data)))
	}
	if err == nil {
		err = temporary.Sync()
	}
	if err = errors.Join(err, temporary.Close()); err != nil {
		_ = os.Remove(temporary.Name())
		return "", err
	}
	return temporary.Name(), nil
}

func (f *Filesystem) newNamespaceFileLocked() (*os.File, error) {
	if spare := f.namespaceSpare; spare != "" {
		f.namespaceSpare = ""
		if info, err := os.Lstat(spare); err == nil && info.Mode().IsRegular() {
			if file, err := os.OpenFile(spare, os.O_WRONLY, 0o600); err == nil {
				return file, nil
			}
		}
		_ = os.Remove(spare)
	}
	return os.CreateTemp(filepath.Join(f.namespaceStore, "fs"), ".namespace-*.tmp")
}

// namespaceKept ends the second name of the list that is in use.
const namespaceKept = "-before.tmp"

// placeManagedNamespaceLocked puts a list that was written before in the place of
// the current one. That needs no room on the disk.
func (f *Filesystem) placeManagedNamespaceLocked(n managedNamespace, written string) error {
	directory := filepath.Join(f.namespaceStore, "fs")
	n.Version = managedNamespaceVersion
	if err := replacefile.Replace(written, filepath.Join(directory, "namespace.json")); err != nil {
		return err
	}
	// The rename is already visible, so memory must agree even if directory
	// synchronization fails and the caller reports the durability error.
	f.managedNamespace = n
	dir, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dirsync.Sync(dir)
}

// renameManagedLocked consumes f.mu. No source bytes are copied or rewritten.
func (f *Filesystem) renameManagedLocked(id, oldPath, newPath string) syscall.Errno {
	defer f.mu.Unlock()
	if _, directory := f.directories[newPath]; directory {
		return syscall.EISDIR
	}
	if info, err := os.Lstat(nativePathFromRoot(f.nativeRoot, newPath)); f.nativeRoot != "" && err == nil && info.IsDir() {
		return syscall.EISDIR
	}
	var cleanup *nativeRenameCleanup
	if f.nativeRoot != "" {
		target := nativePathFromRoot(f.nativeRoot, newPath)
		if info, err := os.Lstat(target); err == nil && info.Mode().IsRegular() {
			if f.nativeSnapshotPathLocked(target) {
				return syscall.EBUSY
			}
			recorded, err := newNativeCleanup(target, info, "")
			if err != nil {
				return errnoFor(err)
			}
			cleanup = &recorded
		}
	}
	if f.namespaceStore == "" {
		// Legacy in-memory fixtures and nonpersistent adapters still support
		// archive/unarchive, but never pretend arbitrary backups are durable.
		if _, exists := f.paths[newPath]; exists {
			return syscall.EEXIST
		}
	}
	if err := moveManagedXattrCarrier(f.nativeRoot, oldPath, newPath); err != nil {
		return errnoFor(err)
	}
	if f.namespaceStore != "" {
		n := f.cloneManagedNamespaceLocked()
		origin := oldPath
		if entry, ok := n.Names[id]; ok {
			origin = entry.Origin
		}
		n.Names[id] = managedName{Path: newPath, Origin: origin}
		f.foldedNameLocked(&n, id, newPath)
		if cleanup != nil {
			n.Cleanup[newPath] = *cleanup
		}
		if displaced := f.paths[newPath]; displaced != "" && displaced != id {
			hideManagedName(&n, displaced, newPath)
		}
		// An entry published for newPath but not mounted yet (backfill or
		// resolve, applied at the next reload) is displaced as well; the
		// namespace must never hold two entries for one path.
		for other, entry := range n.Names {
			if other != id && entry.Path == newPath {
				hideManagedName(&n, other, newPath)
			}
		}
		if err := f.publishManagedNamespaceLocked(n); err != nil {
			_ = moveManagedXattrCarrier(f.nativeRoot, newPath, oldPath)
			return errnoFor(err)
		}
		if cleanup != nil {
			if err := f.cleanupRenamedNativeLocked(newPath, *cleanup); err == nil {
				n = f.cloneManagedNamespaceLocked()
				delete(n.Cleanup, newPath)
				_ = f.publishManagedNamespaceLocked(n)
			}
		}
	}
	delete(f.paths, oldPath)
	f.paths[newPath] = id
	f.detachHandlesLocked(newPath)
	now := time.Now()
	f.bumpDirectoryGenerationLocked(path.Dir(oldPath), now)
	f.bumpDirectoryGenerationLocked(path.Dir(newPath), now)
	for _, h := range f.handles {
		if h.path == oldPath {
			h.path = newPath
		}
	}
	f.bumpNamespaceVersion()
	return 0
}

func (f *Filesystem) nativeSnapshotPathLocked(target string) bool {
	for _, session := range f.sessions {
		if snapshot := session.State().NativeSnapshot.Path; snapshot != "" && filepath.Clean(snapshot) == filepath.Clean(target) {
			return true
		}
	}
	return false
}

func (f *Filesystem) cleanupRenamedNativeLocked(name string, cleanup nativeRenameCleanup) error {
	if f.nativeRoot == "" {
		return errors.New("native root is required for rename replay")
	}
	root, err := os.OpenRoot(f.nativeRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	relative := filepath.FromSlash(strings.TrimPrefix(name, "/"))
	info, err := root.Lstat(relative)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || fileObjectIdentity(info) != cleanup.ObjectID || info.Size() != cleanup.Size || info.ModTime().UnixNano() != cleanup.ModTime {
		return fmt.Errorf("%w: preserving %s", errNativeCleanupNotApplicable, name)
	}
	if cleanup.ObjectID == "" {
		if cleanup.SHA256 == "" {
			return fmt.Errorf("native file %s has no recorded identity; preserving it", name)
		}
		digest, err := hashNativeFile(nativePathFromRoot(f.nativeRoot, name))
		if err != nil {
			return err
		}
		if digest != cleanup.SHA256 {
			return fmt.Errorf("%w: preserving %s", errNativeCleanupNotApplicable, name)
		}
	}
	if err := root.Remove(relative); err != nil {
		return err
	}
	dir, err := root.Open(filepath.Dir(relative))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dirsync.Sync(dir)
}

// Native replacement is a namespace operation, not a compression job. Record
// intent first, use the native rename, then publish native authority. A restart
// completes the intent by matching the source inode, never by guessing bytes.
// That works only until somebody changes the file, so an intent that is settled
// must not stay on the disk: the service could never start again. Hence what
// comes after the rename is written before it, while an error can still be told.
// place renames the file, or gives it a second name.
func (f *Filesystem) importNative(oldPath, newPath string, place func(source, target string) error, second bool) syscall.Errno {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.namespaceStore == "" {
		return syscall.ENOTSUP
	}
	source := nativePathFromRoot(f.nativeRoot, oldPath)
	target := nativePathFromRoot(f.nativeRoot, newPath)
	info, err := os.Lstat(source)
	if err != nil {
		return errnoFor(err)
	}
	if !info.Mode().IsRegular() {
		return syscall.EINVAL
	}
	if _, isDir := f.directories[newPath]; isDir {
		return syscall.EISDIR
	}
	if dest, err := os.Lstat(target); err == nil && dest.IsDir() {
		return syscall.EISDIR
	}
	if f.nativeSnapshotPathLocked(target) {
		return syscall.EBUSY
	}
	displaced := f.paths[newPath]
	if session := f.sessions[displaced]; session != nil {
		if err := session.DeferredRecovery(); err != nil {
			return errnoFor(err)
		}
	}
	n := f.cloneManagedNamespaceLocked()
	n.Move = &nativeRenameIntent{Source: oldPath, Target: newPath, ObjectID: fileObjectIdentity(info), Displaced: displaced}
	if n.Move.ObjectID == "" {
		digest, err := hashNativeFile(source)
		if err != nil {
			return errnoFor(err)
		}
		n.Move.SHA256 = digest
	}
	willStay := second || sameFile(target, n.Move.ObjectID)
	after := f.cloneManagedNamespaceLocked()
	after.Move = n.Move
	applyNativeRename(&after, willStay)
	written, err := f.writeManagedNamespaceLocked(after)
	if err != nil {
		return errnoFor(err)
	}
	defer os.Remove(written)
	before, err := f.keepManagedNamespaceLocked(written)
	if err != nil {
		return errnoFor(err)
	}
	defer os.Remove(before)
	if err := f.publishManagedNamespaceLocked(n); err != nil {
		return errnoFor(err)
	}
	if err := place(source, target); err != nil {
		n.Move = nil
		if f.publishManagedNamespaceLocked(n) != nil {
			_ = f.placeManagedNamespaceLocked(n, before)
			f.managedNamespace = n
		}
		return errnoFor(err)
	}
	stays := sameFile(source, n.Move.ObjectID)
	if stays != willStay {
		applyNativeRename(&n, stays)
		err = f.publishManagedNamespaceLocked(n)
	} else {
		n = after
		if err = f.placeManagedNamespaceLocked(n, written); err != nil {
			err = f.publishManagedNamespaceLocked(n)
		}
	}
	// The durable intent is sufficient for recovery even if the final metadata
	// sync fails after the OS rename. Do not report failure for a completed move.
	if err != nil {
		f.managedNamespace = n
	}
	delete(f.paths, newPath)
	f.detachHandlesLocked(newPath)
	for _, h := range f.handles {
		if h.nativePath == source && !stays {
			h.nativePath = target
			h.path = newPath
		}
	}
	f.bumpDirectoryGenerationLocked(path.Dir(oldPath), time.Now())
	f.bumpDirectoryGenerationLocked(path.Dir(newPath), time.Now())
	f.bumpNamespaceVersion()
	return 0
}

// keepManagedNamespaceLocked gives the list on the disk a second name, next to
// written, or writes it again where there are no second names.
func (f *Filesystem) keepManagedNamespaceLocked(written string) (string, error) {
	kept := strings.TrimSuffix(written, ".tmp") + namespaceKept
	if os.Link(filepath.Join(f.namespaceStore, "fs", "namespace.json"), kept) == nil {
		return kept, nil
	}
	return f.writeManagedNamespaceLocked(f.managedNamespace)
}

// reuseDeletedName gives the name of a deleted folded session back to ordinary
// files. The store remembers the deletion for good, so this has to be written
// down before a file of that name can be created.
func (f *Filesystem) reuseDeletedName(name string) syscall.Errno {
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	if !f.nameDeleted(name) {
		return 0
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, err := os.Lstat(nativePathFromRoot(f.nativeRoot, name)); !errors.Is(err, os.ErrNotExist) {
		return syscall.EBUSY // what was deleted is still being removed
	}
	n := f.cloneManagedNamespaceLocked()
	n.Native[name] = true
	return errnoFor(f.publishManagedNamespaceLocked(n))
}

// unlinkPatience is how long a deletion waits for a file that is being unfolded.
// The macOS extension gives up on an answer after two seconds.
const unlinkPatience = time.Second

// DeletionsWaiting reports whether a file was deleted while the store was busy,
// so that RetireReplacedFiles still has to publish the record.
func (f *Filesystem) DeletionsWaiting() bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for id, entry := range f.managedNamespace.Names {
		if _, published := f.deletedManagedSessions[id]; entry.Removed && !published {
			return true
		}
	}
	return false
}

// recordDeletionLocked makes the deletion of the folded file id at name final,
// given what came of publishing its deletion record. The record needs the store
// for a moment, and background work may have it. The list of names is enough by
// then: it keeps the name gone, also after a restart, and RetireReplacedFiles
// publishes the record later.
func (f *Filesystem) recordDeletionLocked(id, name string, published error) error {
	waits := !errors.Is(published, syscall.EAGAIN) && (errors.Is(published, storage.ErrOperationLockHeld) || errors.Is(published, vfs.ErrSessionDeletionBusy))
	switch {
	case published == nil:
		f.deletedManagedSessions[id] = struct{}{}
	case !waits || f.namespaceStore == "":
		return published
	default:
		n := f.cloneManagedNamespaceLocked()
		hideManagedName(&n, id, name)
		entry := n.Names[id]
		entry.Removed = true
		n.Names[id] = entry
		if err := f.publishManagedNamespaceLocked(n); err != nil && !f.managedNamespace.Names[id].Removed {
			return err
		}
	}
	f.retained[name] = id
	return nil
}

// foldedNameLocked notes that name is a folded session now. A name that was
// deleted before stays marked as native, or that deletion would hide the file
// again as soon as the session is unfolded.
func (f *Filesystem) foldedNameLocked(n *managedNamespace, id, name string) {
	if owner, deleted := f.retained[name]; deleted && owner != id {
		n.Native[name] = true
		return
	}
	delete(n.Native, name)
}

func (f *Filesystem) nameDeleted(name string) bool {
	f.mu.RLock()
	defer f.mu.RUnlock()
	_, deleted := f.retained[name]
	return deleted && f.namespaceStore != "" && f.nativeRoot != "" && f.paths[name] == "" && !f.managedNamespace.Native[name]
}

// applyNativeRename records that the file is at its target. It is at its source
// too if stays is set, because it got a second name.
func applyNativeRename(n *managedNamespace, stays bool) {
	m := n.Move
	if m.Displaced != "" {
		hideManagedName(n, m.Displaced, m.Target)
	}
	// An entry published for the target but not mounted yet is displaced too.
	for id, entry := range n.Names {
		if entry.Path == m.Target && id != m.Displaced {
			hideManagedName(n, id, m.Target)
		}
	}
	if !stays {
		delete(n.Native, m.Source)
	}
	n.Native[m.Target] = true
	n.Move = nil
}

// A native replacement whose fold failed is left alone for a while if the file
// stays unchanged. Most failures only met other work in the store, so the first
// wait is short. Each further failure doubles it. Giving way to a person who
// needs the store counts as a failure too, which keeps folding out of their way.
const (
	failedReplacementFirstRetry = 10 * time.Second
	failedReplacementRetry      = 10 * time.Minute
)

// replacementPassBudget is how long one pass may go on to another file. The
// enrollment cycle waits for its end.
const replacementPassBudget = 2 * time.Minute

type failedNativeReplacement struct {
	info os.FileInfo
	at   time.Time
	wait time.Duration
}

func (r failedNativeReplacement) sameFile(info os.FileInfo) bool {
	return os.SameFile(r.info, info) && r.info.Size() == info.Size() && r.info.ModTime().Equal(info.ModTime())
}

// replacementFailedRecently reports whether this exact version of a native
// replacement already failed to fold within the retry interval.
func (f *Filesystem) replacementFailedRecently(name string, info os.FileInfo) bool {
	f.mu.RLock()
	failed, ok := f.failedReplacements[name]
	f.mu.RUnlock()
	return ok && time.Since(failed.at) < failed.wait && failed.sameFile(info)
}

// SetReplacementFoldPacing lets the service rest between files and end a
// pass before the next file if folding was switched off during the rest.
// stableFor is how long a file must be left alone before it is folded.
func (f *Filesystem) SetReplacementFoldPacing(rest func(context.Context, time.Duration), stop func() bool, stableFor func() time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replacementFoldRest = rest
	f.replacementFoldStop = stop
	f.replacementStableFor = stableFor
}

// seenNativeReplacement is a version of a native replacement and when a pass
// first found it.
type seenNativeReplacement struct {
	size            int64
	modified, since time.Time
}

// stableReplacements returns the names whose file was left alone for as long as
// any other file has to be before it is folded: by its time, and since a pass
// first saw it, because a file can be moved here with an old time. What the first
// pass finds may have waited before the service started, so only its time counts.
func (f *Filesystem) stableReplacements(names []string, root string, stableFor time.Duration) []string {
	f.mu.RLock()
	seen := f.seenReplacements
	f.mu.RUnlock()
	now := time.Now().Round(0) // the time a computer sleeps counts too
	next := make(map[string]seenNativeReplacement, len(names))
	stable := names[:0]
	for _, name := range names {
		info, err := os.Lstat(nativePathFromRoot(root, name))
		if err != nil {
			stable = append(stable, name) // the pass deals with it
			continue
		}
		found, known := seen[name]
		if !known || found.size != info.Size() || !found.modified.Equal(info.ModTime()) {
			found = seenNativeReplacement{size: info.Size(), modified: info.ModTime()}
			if seen != nil {
				found.since = now
			}
		}
		next[name] = found
		if now.Sub(found.since) >= stableFor && now.Sub(info.ModTime()) >= stableFor {
			stable = append(stable, name)
		}
	}
	f.mu.Lock()
	f.seenReplacements = next
	f.mu.Unlock()
	return stable
}

// FoldNativeReplacements is background-only. Native open files are left alone;
// a changed source simply remains native until a later stable attempt.
func (f *Filesystem) FoldNativeReplacements(ctx context.Context, prepare func(context.Context, string, string) (*vfs.Session, io.Closer, error)) error {
	f.mu.RLock()
	folded := make(map[string]bool)
	for _, entry := range f.managedNamespace.Names {
		folded[entry.Path] = true
	}
	var names []string
	for name := range f.managedNamespace.Native {
		if !folded[name] {
			names = append(names, name)
		}
	}
	root, rest, stop, stableFor := f.nativeRoot, f.replacementFoldRest, f.replacementFoldStop, f.replacementStableFor
	f.mu.RUnlock()
	if stableFor != nil {
		names = f.stableReplacements(names, root, stableFor())
	}
	deadline := time.Now().Add(replacementPassBudget)
	var worked time.Time
	for _, name := range names {
		if rest != nil && !worked.IsZero() {
			rest(ctx, time.Since(worked))
			worked = time.Time{}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if time.Now().After(deadline) || stop != nil && stop() {
			return nil
		}
		f.mu.RLock()
		busy := f.nativePathBusyLocked(name)
		f.mu.RUnlock()
		if busy {
			continue
		}
		source := nativePathFromRoot(root, name)
		before, err := os.Lstat(source)
		if errors.Is(err, os.ErrNotExist) {
			f.renameMu.Lock()
			f.mu.Lock()
			if _, statErr := os.Lstat(source); errors.Is(statErr, os.ErrNotExist) && f.managedNamespace.Native[name] {
				n := f.cloneManagedNamespaceLocked()
				delete(n.Native, name)
				err = f.publishManagedNamespaceLocked(n)
			} else {
				err = nil
			}
			f.mu.Unlock()
			f.renameMu.Unlock()
			if err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if f.replacementFailedRecently(name, before) {
			continue
		}
		if _, stored, err := nativezst.ReadMarker(source); stored {
			continue // a .zst file whose content is in the store already
		} else if err != nil {
			return err
		}
		if err := awaitFileClock(ctx, before.ModTime()); err != nil {
			return err
		}
		worked = time.Now()
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return err
		}
		id := "file-" + hex.EncodeToString(random[:])
		f.mu.Lock()
		n := f.cloneManagedNamespaceLocked()
		n.Names[id] = managedName{Origin: name, Pending: true}
		err = f.publishManagedNamespaceLocked(n)
		f.mu.Unlock()
		if err != nil {
			return err
		}
		session, closer, prepareErr := prepare(ctx, source, id)
		owner := newSessionOwner(session, closer)
		// The file may have been renamed away and back, with another one here in
		// between. It looks unchanged then, but the other one was folded.
		var verified os.FileInfo
		if prepareErr == nil && session != nil {
			verified, _ = verifyNativeContent(source, session.State())
		}
		f.renameMu.Lock()
		f.mu.Lock()
		after, statErr := os.Lstat(source)
		unchanged := statErr == nil && os.SameFile(before, after) && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
		folded := unchanged && verified != nil && NativeFileIdentity(verified) == NativeFileIdentity(after)
		n = f.cloneManagedNamespaceLocked()
		if prepareErr != nil || session == nil || !folded || !n.Native[name] || f.nativePathBusyLocked(name) {
			if prepareErr != nil && unchanged {
				if f.failedReplacements == nil {
					f.failedReplacements = make(map[string]failedNativeReplacement)
				}
				wait := failedReplacementFirstRetry
				if failed, ok := f.failedReplacements[name]; ok && failed.sameFile(after) {
					wait = min(2*failed.wait, failedReplacementRetry)
				}
				f.failedReplacements[name] = failedNativeReplacement{info: after, at: time.Now(), wait: wait}
			}
			err = f.releasePreparedLocked(id, name, owner)
			f.mu.Unlock()
			f.renameMu.Unlock()
			if prepareErr != nil && unchanged {
				err = errors.Join(prepareErr, err)
			}
			if err != nil {
				return err
			}
			continue
		}
		cleanup, cleanupErr := newNativeCleanup(source, after, session.State().BaseSHA256)
		if cleanupErr == nil {
			cleanupErr = session.KeepAttributes(after)
		}
		if cleanupErr != nil || (f.foldPaused != nil && f.foldPaused()) {
			// Leave the replacement native and give up what was prepared.
			releaseErr := f.releasePreparedLocked(id, name, owner)
			f.mu.Unlock()
			f.renameMu.Unlock()
			if err := errors.Join(cleanupErr, releaseErr); err != nil {
				return err
			}
			continue
		}
		for other, entry := range n.Names {
			if other != id && entry.Path == name {
				hideManagedName(&n, other, name)
			}
		}
		n.Names[id] = managedName{Origin: name, Path: name}
		f.foldedNameLocked(&n, id, name)
		delete(f.failedReplacements, name)
		n.Cleanup[name] = cleanup
		durable := true
		if err := f.publishManagedNamespaceLocked(n); err != nil {
			// Visible but not synced counts as published (the native file is
			// kept until the background retry has synced the namespace);
			// never visible is given up like any other failure.
			if f.managedNamespace.Names[id].Path != name {
				releaseErr := f.releasePreparedLocked(id, name, owner)
				f.mu.Unlock()
				f.renameMu.Unlock()
				return errors.Join(err, releaseErr)
			}
			durable = false
		}
		f.sessions[id], f.owners[id], f.paths[name] = session, owner, id
		f.ensureDirectoryChainLocked(path.Dir(name))
		f.bumpNamespaceVersion()
		if durable {
			if err := f.cleanupRenamedNativeLocked(name, cleanup); err == nil {
				n = f.cloneManagedNamespaceLocked()
				delete(n.Cleanup, name)
				_ = f.publishManagedNamespaceLocked(n)
			}
		}
		f.mu.Unlock()
		f.renameMu.Unlock()
	}
	return nil
}

type namespaceObjectReader struct {
	loose      *fold.ObjectStore
	packed     vfs.ObjectReader
	mu         sync.Mutex
	cache      map[string][]byte
	cacheBytes int
}

// NamespaceReader serves freshly replaced files before the next pack build.
// Callers doing pack-only retirement proofs must keep using the pack resolver.
func NamespaceReader(store string, packed vfs.ObjectReader) vfs.ObjectReader {
	return &namespaceObjectReader{loose: fold.NewObjectStore(store), packed: packed}
}

// RetireReplacedFiles publishes ordinary deletion authority for overwritten
// inodes, never for named backups. Existing leases continue to delay physical
// removal through the existing deletion recovery/purge protocol.
func (f *Filesystem) RetireReplacedFiles(ctx context.Context) error {
	if err := f.retryAbandoned(); err != nil {
		return err
	}
	f.renameMu.Lock()
	defer f.renameMu.Unlock()
	f.mu.RLock()
	store := f.namespaceStore
	names := make(map[string]managedName)
	for id, entry := range f.managedNamespace.Names {
		if _, deleted := f.deletedManagedSessions[id]; !deleted && entry.Path == "" && !entry.Pending {
			names[id] = entry
		}
	}
	f.mu.RUnlock()
	if len(names) == 0 {
		return nil
	}
	// What took the place of these files has to outlive a power failure first.
	if err := f.syncNamespaceDirectoryLocked(); err != nil {
		return fmt.Errorf("namespace is not durable yet; replaced files wait: %w", err)
	}
	var failed []error
	for id, entry := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := f.retireReplacedFile(ctx, store, id, entry); err != nil {
			failed = append(failed, fmt.Errorf("%s: %w", id, err))
		}
	}
	return errors.Join(failed...)
}

func (f *Filesystem) retireReplacedFile(ctx context.Context, store, id string, entry managedName) error {
	statePath := filepath.Join(store, "fs", "sessions", id, "state.json")
	if _, err := os.Lstat(statePath); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	guard, acquired, err := vfs.TryAcquireWriterLeaseGuard(store, id)
	if err != nil || !acquired {
		return err
	}
	defer guard.Close()
	f.mu.RLock()
	_, opened := f.sessions[id]
	f.mu.RUnlock()
	inspect := vfs.InspectSessionState
	if !opened {
		// After a restart nobody opens this file again. So what a crash cut off
		// in it is finished here, or its deletion would be refused every time.
		inspect = func(path string) (vfs.SessionState, error) {
			return vfs.RecoverSessionJournalWithWriterLease(ctx, path)
		}
	}
	state, err := inspect(statePath)
	if err == nil {
		_, err = vfs.PublishSessionDeletion(store, state, deletionRoute(id, entry))
	}
	if errors.Is(err, storage.ErrOperationLockHeld) || errors.Is(err, vfs.ErrSessionDeletionBusy) {
		return nil
	}
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.deletedManagedSessions[id] = struct{}{}
	owner := f.owners[id]
	delete(f.sessions, id)
	delete(f.owners, id)
	f.mu.Unlock()
	return owner.retire()
}

func deletionRoute(id string, entry managedName) string {
	route := entry.hiddenRoute()
	if entry.Removed {
		return route
	}
	// It was replaced, and its name lives on. This deletion must not claim it:
	// it would hide the next ordinary file there.
	return path.Join(path.Dir(route), ".codexfold-"+id)
}

func (r *namespaceObjectReader) ReadAt(ctx context.Context, ref fold.ObjectRef, dest []byte, offset int64) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if offset < 0 {
		return 0, errors.New("negative object offset")
	}
	if has, ok := r.packed.(interface{ HasObject(fold.ObjectRef) bool }); ok && has.HasObject(ref) {
		return r.packed.ReadAt(ctx, ref, dest, offset)
	}
	r.mu.Lock()
	data := r.cache[ref.SHA256]
	r.mu.Unlock()
	var err error
	if data == nil {
		data, err = r.loose.Read(ref)
		if err == nil && len(data) <= 1<<20 {
			r.mu.Lock()
			if r.cache == nil || r.cacheBytes+len(data) > 1<<20 {
				r.cache = make(map[string][]byte)
				r.cacheBytes = 0
			}
			if r.cache[ref.SHA256] == nil {
				r.cache[ref.SHA256] = data
				r.cacheBytes += len(data)
			}
			r.mu.Unlock()
		}
	}
	if err != nil {
		if r.packed != nil {
			return r.packed.ReadAt(ctx, ref, dest, offset)
		}
		return 0, err
	}
	if offset >= int64(len(data)) {
		return 0, io.EOF
	}
	n := copy(dest, data[offset:])
	if n < len(dest) {
		return n, io.EOF
	}
	return n, nil
}

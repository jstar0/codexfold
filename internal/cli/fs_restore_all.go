package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jstar0/codexfold/internal/buildid"
	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/jstar0/codexfold/internal/nativezst"
	"github.com/jstar0/codexfold/internal/nsroots"
	"github.com/jstar0/codexfold/internal/service"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
	"github.com/spf13/cobra"
)

// The restore marker pauses enrollment while everything is turned back into
// ordinary files, and keeps it paused afterwards until the namespace is
// deactivated or the restore is cancelled; otherwise the next enrollment cycle
// would fold the restored files again.
func restoreMarkerPath(store string) string {
	return filepath.Join(filepath.Clean(store), "fs", "restore-all.json")
}

func restoreAllInProgress(store string) bool {
	_, err := os.Lstat(restoreMarkerPath(store))
	return err == nil
}

type FSRestoreAllResult struct {
	DryRun      bool     `json:"dry_run"`
	Named       []string `json:"named"`
	Restored    []string `json:"restored,omitempty"`
	Failed      []string `json:"failed,omitempty"`
	Hidden      int      `json:"hidden_pending_deletion"`
	Unresolved  []string `json:"unresolved,omitempty"`
	ManagedLeft int      `json:"managed_states_left"`
	// Refused names sessions that were turned back into files, but whose records
	// stay in the store, with the reason. They hold up deactivating.
	Refused []string `json:"refused,omitempty"`
	// StoredOnly names sessions folded by hand that have no ordinary file.
	// They do not hold up deactivating, but deleting the store would lose them.
	StoredOnly []string `json:"only_in_store,omitempty"`
	Ready      bool     `json:"ready_to_deactivate"`

	failedFiles []string // What failed, for a person: the file and the reason.
}

// hurryWhileRestoring wakes the service while files are written back. A file is
// done only when the service has noticed it, which would take up to ten seconds.
//
// Until the restore ends it also stops background cleanup, which may hold the
// writer of every session for minutes. What it would clean up goes anyway.
func hurryWhileRestoring(ctx context.Context, store string, filesystem *mountfs.Filesystem, wake chan<- struct{}) {
	pause := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
		pause = time.Second
		if !restoreAllInProgress(store) {
			continue
		}
		// If this fails, restoring only takes longer.
		_, _ = storage.RequestForegroundAccess(store)
		if !filesystem.HasManagedFiles() {
			continue
		}
		pause = 100 * time.Millisecond
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

// restorePatience is how long restoring goes on without a single file coming
// back, after at least three tries. The background work may hold a file for a
// while when many were written. restorePause is how long it waits between tries.
var restorePatience, restorePause = 30 * time.Second, 2 * time.Second

// restoreLook is how often restoring looks whether the service still works.
var restoreLook = 5 * time.Second

// deletionClock tells how long no deletion has ended. Tests have their own.
var deletionClock = time.Now

// restoreWorkers is how many files are written back at a time. Most of the time
// goes into waiting for the service, which handles all that wait in one round.
// The files themselves are written one after another: see waitToWriteBack.
const restoreWorkers = 8

func newFSRestoreAllCommand() *cobra.Command {
	var codexHome, storeDir, mountPoint, nativeRoot string
	var apply, cancel, jsonOutput bool
	command := &cobra.Command{
		Use:   "restore-all",
		Short: "Turn every folded file back into an ordinary file, as the first step of an uninstall",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			store := resolveFoldStore(home, storeDir)
			mount := defaultMountPoint(home, mountPoint)
			if nativeRoot == "" {
				nativeRoot = filepath.Join(home, "fold-native")
			}
			if cancel {
				if err := os.Remove(restoreMarkerPath(store)); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				_, err := fmt.Fprintln(command.OutOrStdout(), "restore cancelled; enrollment may fold files again")
				return err
			}
			result, err := restoreAll(command.Context(), home, store, mount, nativeRoot, apply)
			// Said whatever became of the rest: the store may be deleted next.
			silent := sync.OnceValue(func() error {
				if err := mountHealthProbe(mount); errors.Is(err, mountid.ErrSilent) {
					return err
				}
				return nil
			})
			stored, listErr := storedOnly(command.Context(), home, store, nativeRoot, func(path string) error {
				if leadsInto(path, mount) {
					return silent()
				}
				return nil
			})
			result.StoredOnly, err = stored, errors.Join(err, listErr)
			if jsonOutput {
				if writeErr := writeJSON(command, result); writeErr != nil {
					return errors.Join(err, writeErr)
				}
				return err
			}
			_, printErr := fmt.Fprintf(command.OutOrStdout(), "dry_run=%t named=%d restored=%d failed=%d hidden=%d unresolved=%d managed_left=%d only_in_store=%d ready_to_deactivate=%t\n",
				result.DryRun, len(result.Named), len(result.Restored), len(result.Failed), result.Hidden, len(result.Unresolved), result.ManagedLeft, len(result.StoredOnly), result.Ready)
			if len(result.failedFiles) != 0 && printErr == nil {
				_, printErr = fmt.Fprintf(command.OutOrStdout(), "Keep fold-store, fold-native and the session folders. CodexFold could not restore these files:\n%s\n", strings.Join(result.failedFiles, "\n"))
			}
			if len(result.StoredOnly) != 0 && printErr == nil {
				_, printErr = fmt.Fprintf(command.OutOrStdout(), "These sessions were folded by hand and have no ordinary file. Before you delete %s, put back each one you want to keep with `codexfold materialize <session-id>`:\n%s\n",
					store, strings.Join(result.StoredOnly, "\n"))
			}
			return errors.Join(err, printErr)
		},
	}
	command.Flags().StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
	command.Flags().StringVar(&storeDir, "store", "", "Fold store directory; defaults to <codex-home>/fold-store")
	command.Flags().StringVar(&mountPoint, "mount", "", "Mounted CodexFold filesystem path; defaults to <codex-home>/fold-fs")
	command.Flags().StringVar(&nativeRoot, "native-root", "", "Native rollout root; defaults to <codex-home>/fold-native")
	command.Flags().BoolVar(&apply, "apply", false, "Restore; omitted means report what would be restored")
	command.Flags().BoolVar(&cancel, "cancel", false, "Remove the restore marker so enrollment resumes")
	command.Flags().BoolVar(&jsonOutput, "json", false, "Emit JSON output")
	return command
}

func restoreAll(ctx context.Context, home, store, mount, nativeRoot string, apply bool) (FSRestoreAllResult, error) {
	result := FSRestoreAllResult{DryRun: !apply}
	owner := &mountlessService{home: home, store: store, mount: mount, nativeRoot: nativeRoot}
	defer func() { _ = owner.Close() }()
	if apply {
		if _, err := owner.takeOver(ctx); err != nil {
			return result, err
		}
	}
	snapshot, err := mountfs.ManagedNamespaceSnapshotFromStore(store)
	if err != nil {
		return result, err
	}
	for id, route := range snapshot.Routes {
		if route == "" {
			result.Hidden++
		} else {
			result.Named = append(result.Named, id)
		}
	}
	for id, conflict := range snapshot.Unresolved {
		result.Unresolved = append(result.Unresolved, fmt.Sprintf("%s (%s)", id, conflict.Reason))
	}
	sort.Strings(result.Named)
	sort.Strings(result.Unresolved)
	if len(result.Unresolved) != 0 {
		return result, fmt.Errorf("%d managed session(s) have no resolved route; resolve them first with `fs namespace resolve`", len(result.Unresolved))
	}
	if !snapshot.Complete {
		return result, errors.New("the daemon has not finished naming legacy managed sessions; start `fs serve` and retry")
	}
	if apply {
		if err := writeJSONAtomically(restoreMarkerPath(store), map[string]string{"started_at": time.Now().UTC().Format(time.RFC3339)}); err != nil {
			return result, err
		}
		// A Codex .zst fold pass that began before the marker finishes before
		// this continues; every later pass sees the marker and stops.
		gate, err := nativezst.WaitGate(ctx, store)
		if err != nil {
			return result, err
		}
		_ = gate.Close()
		// An enrollment the daemon claimed before the marker existed still
		// publishes; wait for every request to be answered first.
		if err := waitForEnrollmentRequestsDrained(ctx, store, 30*time.Minute); err != nil {
			return result, err
		}
		failed := make(map[string]string)
		var routes map[string]string
		done := make(map[string]bool)
		progress, tries := time.Now(), 0
		restored := func(id string) {
			delete(failed, id)
			if !done[id] {
				done[id] = true
				result.Restored = append(result.Restored, id)
				progress, tries = time.Now(), 0
			}
		}
		// Files published while earlier ones were restored are picked up by
		// the next round, and one that failed because the service was busy
		// with it is tried again. This goes on for as long as it gets somewhere.
		// What still fails after that is reported.
		for {
			current, err := mountfs.ManagedNamespaceSnapshotFromStore(store)
			if err != nil {
				return result, err
			}
			routes = current.Routes
			for id := range failed {
				if _, named := current.Routes[id]; !named {
					// The service finished what the command had given up on.
					restored(id)
				}
			}
			pending := make([]string, 0)
			for id, route := range current.Routes {
				if route != "" {
					pending = append(pending, id)
				}
			}
			if len(pending) == 0 || tries >= 3 && time.Since(progress) > restorePatience {
				break
			}
			sort.Strings(pending)
			if len(failed) != 0 {
				select {
				case <-ctx.Done():
				case <-time.After(restorePause):
				}
			}
			tries++
			withoutMount, err := owner.takeOver(ctx)
			if err != nil {
				return result, err
			}
			// Measured once for all of them: folding is paused, so the store does
			// not grow. Without it every rollback measures the store itself.
			var known []string
			if withoutMount {
				known = append(known, "--without-mount")
			}
			if inventory, err := storage.Scan(ctx, storage.Options{StoreDir: store, AllowMetadataIssues: true}); err == nil {
				known = append(known, "--store-bytes", strconv.FormatInt(inventory.TotalPhysicalBytes, 10))
			}
			// The service may hang or end in the middle. Every file would then
			// wait in vain, so the rest is left to the next round.
			var changed atomic.Bool
			var watchErr error
			roundDone, watchDone := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(watchDone)
				for {
					select {
					case <-roundDone:
						return
					case <-time.After(restoreLook):
					}
					now, err := owner.takeOver(ctx)
					if err != nil || now != withoutMount {
						watchErr = err
						changed.Store(true)
						return
					}
				}
			}()
			next := make(chan string)
			var mu sync.Mutex
			var workers sync.WaitGroup
			for range min(restoreWorkers, len(pending)) {
				workers.Go(func() {
					for id := range next {
						err := runEnrollmentCommand(ctx, append([]string{
							"fs", "rollback", id, "--canonical-namespace", "--apply",
							"--codex-home", home, "--store", store, "--mount", mount, "--native-root", nativeRoot,
						}, known...))
						mu.Lock()
						if err != nil {
							failed[id] = err.Error()
						} else {
							restored(id)
						}
						mu.Unlock()
					}
				})
			}
			for _, id := range pending {
				if ctx.Err() != nil || changed.Load() {
					break
				}
				next <- id
			}
			close(next)
			workers.Wait()
			close(roundDone)
			<-watchDone
			if err := cmp.Or(ctx.Err(), watchErr); err != nil {
				return result, err
			}
		}
		for id, reason := range failed {
			result.Failed = append(result.Failed, fmt.Sprintf("%s: %s", id, reason))
			result.failedFiles = append(result.failedFiles, fmt.Sprintf("%s: %s", homeRolloutPath(home, routes[id]), plainReason(reason)))
		}
		sort.Strings(result.Failed)
		sort.Strings(result.failedFiles)
		if err := runEnrollmentCommand(ctx, []string{"fs", "native-zst", "restore", "--all", "--apply", "--codex-home", home, "--store", store, "--native-root", nativeRoot}); err != nil {
			result.Failed = append(result.Failed, fmt.Sprintf("native .zst restore: %v", err))
			result.failedFiles = append(result.failedFiles, "files that Codex had compressed: "+plainReason(err.Error()))
		}
	}
	// Readiness is decided from the store as it is now, twice a moment apart:
	// a background fold that passed its pause check just before the marker
	// was written finishes within milliseconds and shows up in the second.
	var namedLeft, nativeWork, finishing int
	var refused map[string]string
	ready := func() (bool, error) {
		final, err := mountfs.ManagedNamespaceSnapshotFromStore(store)
		if err != nil {
			return false, err
		}
		namedLeft, result.Hidden = 0, 0
		for id, route := range final.Routes {
			if route != "" {
				namedLeft++
			} else if !managedObjectGone(store, id, true, false) {
				result.Hidden++
			}
		}
		// After the deletions: one that ends between the two looks counts as a
		// deletion, which is waited for, and not as a state nobody takes away.
		states, issues, err := vfs.DiscoverSessionStatesDetailedReadOnly(store)
		if err != nil {
			return false, err
		}
		result.ManagedLeft = len(states) + len(issues)
		finishing, refused = 0, nil
		if result.ManagedLeft != 0 && namedLeft == 0 {
			if refused, finishing, err = refusedRetirements(home, store, mount, nativeRoot); err != nil {
				return false, err
			}
		}
		// Native replacements are ordinary files already; they need no restore.
		nativeWork = final.Cleanups + foldedNativeZstCount(ctx, store, nativeRoot)
		if final.Moving {
			nativeWork++
		}
		return result.ManagedLeft == 0 && namedLeft == 0 && result.Hidden == 0 && nativeWork == 0 &&
			len(final.Unresolved) == 0 && !enrollmentRequestsPending(store), nil
	}
	first, err := ready()
	// A file that was deleted, or folded again under a new record, goes in steps
	// that take the service up to half a minute. Nothing else holds this up. Many
	// may be waiting, so the time counts from the last one that went away.
	for started, least := deletionClock(), result.Hidden+finishing; apply && err == nil && result.Hidden+finishing != 0 && namedLeft == 0 && len(result.Failed) == 0 && deletionClock().Sub(started) < 2*restorePatience; first, err = ready() {
		if result.Hidden+finishing < least {
			started, least = deletionClock(), result.Hidden+finishing
		}
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-time.After(restorePause):
		}
	}
	if err != nil {
		return result, err
	}
	if apply && first {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		case <-time.After(2 * time.Second):
		}
		if first, err = ready(); err != nil {
			return result, err
		}
	}
	result.Ready = apply && len(result.Failed) == 0 && first
	if len(result.Failed) != 0 {
		return result, fmt.Errorf("%d restore step(s) failed. Keep fold-store, fold-native and the session folders until you have verified the files", len(result.Failed))
	}
	for _, id := range slices.Sorted(maps.Keys(refused)) {
		result.Refused = append(result.Refused, id+": "+refused[id])
	}
	if apply && len(result.Refused) != 0 {
		return result, fmt.Errorf("not ready to deactivate: %d session(s) were turned back into files before, but their records stay in the store:\n%s", len(result.Refused), strings.Join(result.Refused, "\n"))
	}
	if apply && !result.Ready {
		return result, fmt.Errorf("not ready to deactivate: %d managed state(s), %d named file(s), %d deletion(s) and %d native step(s) left; keep `fs serve` running and retry", result.ManagedLeft, namedLeft, result.Hidden, nativeWork)
	}
	return result, nil
}

// mountlessService does the part of the service in writing files back when its
// mount does not come up. It holds the lock of the service, so the two never own
// a session at the same time, and both end with the process that holds it.
type mountlessService struct {
	home, store, mount, nativeRoot string

	cancel context.CancelFunc
	ended  chan error

	other otherService
}

// mountPatience is how long a service that holds its lock may take to mount, and
// how long it may be silent. It is waited for once, not for every file.
var mountPatience = 30 * time.Second

// takeOver reports whether files have to be written back without the mount. It
// starts the missing service unless another one runs, which then answers itself.
// One that hangs is ended.
func (m *mountlessService) takeOver(ctx context.Context) (bool, error) {
	for {
		if m.ended != nil {
			select {
			case err := <-m.ended:
				m.ended = nil
				return false, fmt.Errorf("write files back without the mount: %w", cmp.Or(err, ctx.Err(), errors.New("the service ended")))
			default:
				return true, nil
			}
		}
		asked := time.Now()
		err := mountHealthProbe(m.mount)
		if err == nil {
			m.other = otherService{}
			return false, nil
		}
		if !errors.Is(err, mountid.ErrSilent) {
			m.other.silentSince = time.Time{}
		} else if m.other.silentSince.IsZero() {
			m.other.silentSince = asked
		}
		err = m.start(ctx)
		if err == nil {
			continue
		}
		if !errors.Is(err, service.ErrProcessLockHeld) {
			return false, fmt.Errorf("write files back without the mount: %w", err)
		}
		if ready, err := m.other.mayBeAsked(filepath.Join(m.store, "fs", "service.lock")); ready || err != nil {
			return ready, err
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// otherService is a running service whose mount does not work.
type otherService struct {
	silentSince time.Time // since when its mount does not answer

	pid          int // 0 when a full disk had no room for it
	heldSince    time.Time
	progress     string
	stoppedSince time.Time // since when it has not run at all
	ended        time.Time
}

// mayBeAsked reports whether the service has had its time to mount and shows a
// sign of life, so that it can do its part without a mount. Until then it may be
// starting, or it tries to mount again and again and lets go of its lock in
// between.
//
// A service that gives no sign of life for mountPatience is ended. What programs
// wrote is safe, and those that wait for the mount go on with an error.
func (o *otherService) mayBeAsked(lockPath string) (bool, error) {
	lock, err := service.InspectProcessLock(lockPath)
	if err == nil && !lock.Held {
		return false, nil // It has just let go.
	}
	now := time.Now()
	if lock.PID != o.pid || o.heldSince.IsZero() {
		*o = otherService{silentSince: o.silentSince, pid: lock.PID, heldSince: now}
	}
	patient := now.Sub(o.heldSince) <= mountPatience
	if !service.CanEndHanging || o.pid == 0 {
		return !patient, nil
	}
	if !o.ended.IsZero() {
		if now.Sub(o.ended) > mountPatience {
			return false, fmt.Errorf("the service hangs and cannot be ended (process %d). Restart the computer and try again", o.pid)
		}
		return false, nil
	}
	if progress := service.ProcessProgress(o.pid); progress == "" || progress != o.progress {
		o.progress, o.stoppedSince = progress, now
	}
	silent := !o.silentSince.IsZero()
	if stopped := now.Sub(o.stoppedSince); stopped <= mountPatience && !(silent && now.Sub(o.silentSince) > mountPatience) {
		// One that works does something every second. One that has just stopped is
		// not asked, but watched until its time is up.
		return !patient && !silent && stopped < mountPatience/6, nil
	}
	if err := service.EndHanging(lockPath, o.pid); errors.Is(err, service.ErrNotTheService) {
		return false, nil // It has just ended.
	} else if err != nil {
		return false, err
	}
	o.ended, o.silentSince = now, time.Time{}
	return false, nil
}

func (m *mountlessService) start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	ready, ended := make(chan struct{}), make(chan error, 1)
	command := newFSServeCommandWith(func() { close(ready) })
	command.SetArgs([]string{"--apply", "--canonical-namespace", "--codex-home", m.home, "--store", m.store, "--mount", m.mount, "--native-root", m.nativeRoot})
	command.SetOut(io.Discard)
	command.SetErr(os.Stderr)
	command.SilenceUsage, command.SilenceErrors = true, true
	go func() { ended <- command.ExecuteContext(ctx) }()
	select {
	case err := <-ended:
		cancel()
		return err
	case <-ready:
		m.cancel, m.ended = cancel, ended
		return nil
	}
}

// Close ends the service and lets go of its lock.
func (m *mountlessService) Close() error {
	if m.ended == nil {
		return nil
	}
	m.cancel()
	err := <-m.ended
	m.ended = nil
	return err
}

// plainReason leaves out the command that failed, and says what a full disk means.
func plainReason(reason string) string {
	if strings.Contains(reason, string(storage.RejectionFreeSpaceReserve)) {
		return "there is not enough room on the disk beyond the space that CodexFold always leaves free"
	}
	if _, cause, found := strings.Cut(reason, ": error: "); found {
		return cause
	}
	return reason
}

// storedOnly finds the sessions folded by hand, which the service never knew,
// whose content is in no session file, as after `fold --remove-source`. Such a
// file may also have been changed elsewhere or deleted on purpose since. That
// cannot be told from here, so the person decides. A record that cannot be read
// is listed as well. The record of a session that got its file back outside the
// store stays, and is not listed: the file has a record of its own once it is
// folded again.
//
// hangs says whether looking up a path would never return, because it leads
// through a mount that does not answer. That only counts when nothing else says
// where the content of a session is.
func storedOnly(ctx context.Context, home, store, nativeRoot string, hangs func(path string) error) ([]string, error) {
	entries, err := os.ReadDir(filepath.Dir(fold.ManifestPath(store, "any")))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []string
	var back map[string][]string
	var bySize map[int64][]string
	for _, entry := range entries {
		id, isManifest := strings.CutSuffix(entry.Name(), ".json")
		if !isManifest || entry.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(store, "fs", "sessions", id)); err == nil {
			continue // The service has this one and writes it back.
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		manifest, err := fold.LoadManifest(store, id)
		if err != nil {
			found = append(found, id)
			continue
		}
		if back == nil {
			if back, err = writtenBack(store); err != nil {
				return nil, err
			}
		}
		if records := back[id]; len(records) != 0 {
			record, err := buildid.FileSHA256(fold.ManifestPath(store, id))
			if err != nil {
				return nil, err
			}
			if slices.Contains(records, record) {
				continue
			}
		}
		// While CodexFold is on, an ordinary file is under the native root, and
		// its own path leads through the mount.
		if native, err := canonicalNativeRoute(home, nativeRoot, manifest.Session.RolloutPath); err == nil {
			if info, err := os.Lstat(native); err == nil && info.Mode().IsRegular() {
				continue
			}
		}
		unknown := hangs(manifest.Session.RolloutPath)
		if unknown == nil {
			if _, err := os.Stat(manifest.Session.RolloutPath); err == nil {
				continue
			}
		}
		if bySize == nil {
			if bySize, err = sessionFilesBySize(home, nativeRoot); err != nil {
				return nil, err
			}
		}
		moved := false
		for _, path := range bySize[manifest.Source.Bytes] {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if sum, err := buildid.FileSHA256(path); err == nil && sum == manifest.Source.SHA256 {
				moved = true
				break
			}
		}
		if !moved && unknown != nil {
			return nil, fmt.Errorf("look for the file of session %s: %w", id, unknown)
		}
		if !moved {
			found = append(found, id)
		}
	}
	return found, nil
}

// leadsInto reports whether path leads to or through the mount, and follows the
// links in it. It never touches the mount, which may not answer.
func leadsInto(path, mount string) bool {
	mounts := []string{filepath.Clean(mount)}
	if parent, err := realFolder(filepath.Dir(mount)); err == nil {
		mounts = append(mounts, filepath.Join(strings.TrimPrefix(parent, `\\?\`), filepath.Base(mount)))
	}
	path = filepath.Clean(path)
	for range 40 { // as many links as Linux follows
		root := filepath.VolumeName(path) + string(filepath.Separator)
		if !strings.HasPrefix(path, root) {
			return true // Nobody knows where it leads.
		}
		at, rest, linked := root, path[len(root):], false
		for rest != "" && !linked {
			var name string
			name, rest, _ = strings.Cut(rest, string(filepath.Separator))
			next := filepath.Join(at, name)
			if slices.ContainsFunc(mounts, func(mount string) bool {
				return next == mount || runtime.GOOS == "windows" && strings.EqualFold(next, mount)
			}) {
				return true
			}
			info, err := os.Lstat(next)
			if err != nil {
				return false // Nothing is there, so nothing is looked up behind it.
			}
			if info.Mode()&(os.ModeSymlink|os.ModeIrregular) == 0 {
				at = next
				continue
			}
			target, err := os.Readlink(next)
			if err != nil {
				return true
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(at, target)
			}
			path, linked = filepath.Join(target, rest), true
		}
		if !linked {
			return false
		}
	}
	return true
}

// writtenBack returns the hashes of the records whose sessions got an ordinary
// file back, by session. The state they had until then is kept. `fs rollback`
// without --canonical-namespace puts the file into the store, where it does not
// count: it goes when the store is deleted.
func writtenBack(store string) (map[string][]string, error) {
	records := map[string][]string{}
	folder := filepath.Join(store, "fs", "retired")
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		var state vfs.SessionState
		directory := filepath.Join(folder, entry.Name())
		data, err := os.ReadFile(filepath.Join(directory, "state.json"))
		if err != nil || json.Unmarshal(data, &state) != nil || !validSessionID(state.SessionID) {
			continue // It proves nothing.
		}
		if copies, err := os.ReadDir(filepath.Join(store, "fs", "fallbacks", state.SessionID)); len(copies) != 0 || err != nil && !errors.Is(err, os.ErrNotExist) {
			continue
		}
		// Older versions put it next to the state.
		_, current := os.Lstat(filepath.Join(directory, "fallback-current.jsonl"))
		_, quarantine := os.Lstat(filepath.Join(directory, "quarantine-current.jsonl"))
		if errors.Is(current, os.ErrNotExist) && errors.Is(quarantine, os.ErrNotExist) {
			records[state.SessionID] = append(records[state.SessionID], state.ManifestSHA256)
		}
	}
	return records, nil
}

// sessionFilesBySize lists the ordinary files in the session folders, which are
// under the native root while CodexFold is on.
func sessionFilesBySize(home, nativeRoot string) (map[int64][]string, error) {
	files := make(map[int64][]string)
	for _, root := range []string{home, nativeRoot} {
		for _, name := range nsroots.Names() {
			err := filepath.WalkDir(filepath.Join(root, name), func(path string, entry fs.DirEntry, err error) error {
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				if err != nil || !entry.Type().IsRegular() {
					return err
				}
				info, err := entry.Info()
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				if err != nil {
					return err
				}
				files[info.Size()] = append(files[info.Size()], path)
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	return files, nil
}

// Namespace operator commands. The daemon is the only writer of the
// namespace, so `resolve` drops a request the daemon executes.

type namespaceRequest struct {
	Op    string `json:"op"`
	ID    string `json:"id"`
	Route string `json:"route"`
}

func namespaceRequestDirectory(store string) string {
	return filepath.Join(filepath.Clean(store), "fs", "requests", "namespace")
}

func processNamespaceRequests(filesystem *mountfs.Filesystem, store string) error {
	directory := namespaceRequestDirectory(store)
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") || filepath.Ext(name) != ".json" || strings.HasSuffix(name, ".result.json") {
			continue
		}
		path := filepath.Join(directory, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var request namespaceRequest
		outcome := map[string]string{"at": time.Now().UTC().Format(time.RFC3339)}
		if json.Unmarshal(data, &request) != nil || request.Op != "resolve" {
			outcome["error"] = "unsupported namespace request"
		} else if err := filesystem.ResolveManagedRoute(request.ID, request.Route); err != nil {
			outcome["error"] = err.Error()
		} else {
			outcome["resolved"] = request.ID + " -> " + request.Route
		}
		if err := writeJSONAtomically(filepath.Join(directory, name[:len(name)-5]+".result.json"), outcome); err != nil {
			return err
		}
		_ = os.Remove(path)
	}
	return nil
}

func newFSNamespaceBackfillCommand() *cobra.Command {
	var codexHome, storeDir, mountPoint, nativeRoot string
	command := &cobra.Command{
		Use:   "backfill",
		Short: "Show how legacy managed sessions would be named (read-only; the daemon applies it at start)",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			store := resolveFoldStore(home, storeDir)
			if nativeRoot == "" {
				nativeRoot = filepath.Join(home, "fold-native")
			}
			snapshot, err := mountfs.ManagedNamespaceSnapshotFromStore(store)
			if err != nil {
				return err
			}
			deletions, err := vfs.DiscoverSessionDeletions(store)
			if err != nil {
				return err
			}
			states, issues, err := vfs.DiscoverSessionStatesDetailedReadOnly(store)
			if err != nil {
				return err
			}
			states, issues = filterDeletedSessionMetadata(states, issues, deletedSessionIDs(deletions))
			extras := routeBackfillExtras{Issues: issues}
			deleted := deletedSessionIDs(deletions)
			if registry, err := LoadManagedSessionRegistry(store); err == nil {
				for _, entry := range registry.Entries {
					if _, gone := deleted[entry.ID]; !gone {
						extras.Registered = append(extras.Registered, entry.ID)
					}
				}
			}
			return writeJSON(command, planRouteBackfill(home, defaultMountPoint(home, mountPoint), store, nativeRoot, snapshot, states, extras))
		},
	}
	command.Flags().StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
	command.Flags().StringVar(&storeDir, "store", "", "Fold store directory; defaults to <codex-home>/fold-store")
	command.Flags().StringVar(&mountPoint, "mount", "", "Mounted CodexFold filesystem path; defaults to <codex-home>/fold-fs")
	command.Flags().StringVar(&nativeRoot, "native-root", "", "Native rollout root; defaults to <codex-home>/fold-native")
	return command
}

func newFSNamespaceResolveCommand() *cobra.Command {
	var codexHome, storeDir string
	var route string
	var timeout time.Duration
	command := &cobra.Command{
		Use:   "resolve <session-id>",
		Short: "Give an unresolved managed session a free route (executed by the running daemon)",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			store := resolveFoldStore(home, storeDir)
			if !validSessionID(args[0]) {
				return errors.New("unsafe session id")
			}
			token, err := newEnrollmentID()
			if err != nil {
				return err
			}
			directory := namespaceRequestDirectory(store)
			if err := writeJSONAtomically(filepath.Join(directory, token+".json"), namespaceRequest{Op: "resolve", ID: args[0], Route: route}); err != nil {
				return err
			}
			deadline := time.Now().Add(timeout)
			resultPath := filepath.Join(directory, token+".result.json")
			for time.Now().Before(deadline) {
				if data, err := os.ReadFile(resultPath); err == nil {
					_ = os.Remove(resultPath)
					var outcome map[string]string
					if err := json.Unmarshal(data, &outcome); err != nil {
						return err
					}
					if outcome["error"] != "" {
						return errors.New(outcome["error"])
					}
					_, err := fmt.Fprintln(command.OutOrStdout(), outcome["resolved"])
					return err
				}
				select {
				case <-command.Context().Done():
					return command.Context().Err()
				case <-time.After(200 * time.Millisecond):
				}
			}
			_ = os.Remove(filepath.Join(directory, token+".json"))
			return errors.New("the daemon did not answer; is `fs serve` running?")
		},
	}
	command.Flags().StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
	command.Flags().StringVar(&storeDir, "store", "", "Fold store directory; defaults to <codex-home>/fold-store")
	command.Flags().StringVar(&route, "route", "", "Route, such as /sessions/2026/01/02/file.jsonl, to publish the session at")
	command.Flags().DurationVar(&timeout, "timeout", 30*time.Second, "How long to wait for the daemon")
	_ = command.MarkFlagRequired("route")
	return command
}

// enrollmentRequestsPending reports a request that is waiting or being worked
// on by the daemon.
func enrollmentRequestsPending(store string) bool {
	entries, err := os.ReadDir(enrollmentRequestDirectory(store))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		// Unknown counts as pending: readiness must never be guessed.
		return true
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".result.json") {
			continue
		}
		if strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".working") {
			return true
		}
	}
	return false
}

func waitForEnrollmentRequestsDrained(ctx context.Context, store string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for enrollmentRequestsPending(store) {
		if time.Now().After(deadline) {
			return errors.New("enrollment requests are still being worked on; retry restore-all once they finish")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil
}

// foldedNativeZstCount counts Codex .zst files whose data still lives in the
// store: any file carrying the fold marker, whatever it was renamed to, and a
// converted file that lost its marker (found through the conversion journal).
// A walk that cannot inspect everything counts as unfinished work.
func foldedNativeZstCount(ctx context.Context, store, nativeRoot string) int {
	source := nativezst.NewSource(store, storePacks{})
	defer source.Close()
	outstanding, err := nativezst.FindOutstanding(ctx, store, nativeRoot, source)
	if err != nil {
		return 1
	}
	return outstanding.Count()
}

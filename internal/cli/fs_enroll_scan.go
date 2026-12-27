package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/nativezst"
	"github.com/jstar0/codexfold/internal/nsroots"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
)

// enrollmentCandidate is one file eligible for folding.
type enrollmentCandidate struct {
	Route string
	// Native is the ordinary file that changes when somebody writes: the file
	// itself, or what CodexFold keeps the changes to a folded file in.
	Native   string
	Identity mountfs.NativeIdentity
	// Again marks a folded file that is to be folded anew.
	Again bool
}

// scanEnrollmentCandidates walks the native tree instead of Codex's thread
// index. Every file is its own candidate: originals, continuation rollouts,
// forks and subagent rollouts alike. So is a folded file that much was written
// to since. A candidate's key combines its route and
// file object, so a replaced file starts its stability observation afresh.
// The returned sessions are what the planner consumes: RolloutPath is the
// Codex-visible path.
func scanEnrollmentCandidates(ctx context.Context, home, nativeRoot, store string) ([]codex.Session, map[string]enrollmentCandidate, error) {
	if restoreAllInProgress(store) {
		// Everything is being turned back into ordinary files.
		return nil, map[string]enrollmentCandidate{}, nil
	}
	excluded, err := mountfs.EnrollmentExcludedRoutes(store)
	if err != nil {
		return nil, nil, err
	}
	sessions := make([]codex.Session, 0)
	candidates := make(map[string]enrollmentCandidate)
	add := func(candidate enrollmentCandidate, modified time.Time, archived bool) {
		digest := sha256.Sum256([]byte(candidate.Route + "\x00" + candidate.Identity.Object))
		key := "candidate-" + hex.EncodeToString(digest[:16])
		candidates[key] = candidate
		sessions = append(sessions, codex.Session{
			ID:          key,
			RolloutPath: homeRolloutPath(home, candidate.Route),
			UpdatedAt:   modified.Unix(),
			Archived:    archived,
		})
	}
	for _, top := range nsroots.All() {
		root := filepath.Join(nativeRoot, top.Name)
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				if errors.Is(walkErr, os.ErrNotExist) {
					return nil
				}
				return walkErr
			}
			name := entry.Name()
			if entry.IsDir() {
				if strings.HasPrefix(name, ".") && path != root {
					return filepath.SkipDir
				}
				return nil
			}
			if !entry.Type().IsRegular() || strings.HasPrefix(name, ".") {
				return nil
			}
			relative, err := filepath.Rel(nativeRoot, path)
			if err != nil {
				return nil
			}
			route := "/" + filepath.ToSlash(relative)
			if excluded[route] {
				return nil
			}
			info, err := entry.Info()
			if err != nil || info.Size() == 0 {
				return nil
			}
			// Compressed bytes have nothing to share. The .zst folder stores
			// what is inside them instead.
			if nativezst.IsCompressed(path) {
				return nil
			}
			add(enrollmentCandidate{Route: route, Native: path, Identity: mountfs.NativeFileIdentity(info)}, info.ModTime(), top.Archived)
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	written, err := writtenSinceFolded(ctx, store)
	if err != nil {
		return nil, nil, err
	}
	for _, candidate := range written {
		add(candidate, time.Unix(0, candidate.Identity.ModTimeNs), nsroots.Archived(candidate.Route))
	}
	return sessions, candidates, nil
}

// foldAgainBytes is how much must have been written to a folded file before it
// is worth folding again. Every time leaves a record of some 16 KB behind.
const foldAgainBytes = 1 << 20

// writtenSinceFolded finds the folded files that are worth folding again. A
// write into the middle of a folded file makes all of it an ordinary file; what
// is added at the end is kept next to the folded part, and folding that means
// reading the whole file, so it also has to be a sixteenth of it.
func writtenSinceFolded(ctx context.Context, store string) ([]enrollmentCandidate, error) {
	retention, err := storage.LoadRetentionPolicy(store)
	if err != nil {
		return nil, err
	}
	if retention.NativeSnapshots == storage.NativeSnapshotRetentionManual {
		// The original of every fold is kept, so there is nothing to gain.
		return nil, nil
	}
	routes, err := mountfs.ManagedNamespaceRoutes(store)
	if err != nil {
		return nil, err
	}
	// What is wrong with a file is reported elsewhere; it is left alone here.
	states, err := enrollmentSessionStates(ctx, store, vfs.DiscoverSessionStates)
	if err != nil {
		if states, _, err = vfs.DiscoverSessionStatesDetailedReadOnly(store); err != nil {
			return nil, err
		}
	}
	var written []enrollmentCandidate
	for _, state := range states {
		route := routes[state.SessionID]
		if route == "" || state.NativeSnapshot.Path != "" {
			continue // hidden, or its last fold is not finished
		}
		path, folded := state.BackingPath, int64(0)
		if path == "" {
			path, folded = state.DeltaPath, state.BaseBytes
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() < max(foldAgainBytes, (folded+info.Size())/16) {
			continue
		}
		written = append(written, enrollmentCandidate{Route: route, Native: path, Identity: mountfs.NativeFileIdentity(info), Again: true})
	}
	return written, nil
}

package vfs

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jstar0/codexfold/internal/storage"
)

type stateInspectionEntry struct {
	state SessionState
	files map[string]os.FileInfo
	at    time.Time
}

// StateInspectionCache is scoped to a live read-only observer. Mutation and
// deletion fences must continue to use uncached inspection. Only unchanged
// primary/catalog/checkpoint identities are reused. A one-minute upper bound
// forces occasional full decoding even if every metadata stamp remains stable;
// the managed reload's ten-second poll still detects real file changes through
// the stamps without decoding every session on every poll.
type StateInspectionCache struct {
	mu      sync.Mutex
	entries map[string]stateInspectionEntry
}

const stateInspectionCacheLifetime = time.Minute

func (c *StateInspectionCache) Discover(root string) ([]SessionState, []SessionStateIssue, error) {
	return discoverSessionStatesDetailed(root, c.Inspect)
}

func inspectionStamp(paths []string) (map[string]os.FileInfo, error) {
	result := make(map[string]os.FileInfo, len(paths))
	for _, path := range paths {
		info, err := storage.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			result[path] = nil
			continue
		}
		if err != nil {
			return nil, err
		}
		result[path] = info
	}
	return result, nil
}
func inspectionStampMatches(a, b map[string]os.FileInfo) bool {
	for path, info := range a {
		other, ok := b[path]
		if !ok || !storage.FileMetadataUnchanged(info, other) {
			return false
		}
	}
	return true
}

func (c *StateInspectionCache) Inspect(path string) (SessionState, error) {
	path = filepath.Clean(path)
	if cached, ok := c.take(path); ok && time.Since(cached.at) < stateInspectionCacheLifetime {
		paths := make([]string, 0, len(cached.files))
		for p := range cached.files {
			paths = append(paths, p)
		}
		current, err := inspectionStamp(paths)
		if err == nil && inspectionStampMatches(cached.files, current) {
			c.keep(path, cached)
			return cached.state, nil
		}
	}
	directory := filepath.Dir(path)
	paths := []string{directory, path, filepath.Join(directory, stateCatalogFilename)}
	readAt := time.Now()
	before, stampErr := inspectionStamp(paths)
	if catalog, err := loadStateCatalog(directory); err == nil {
		paths = append(paths, filepath.Join(directory, stateGenerationsDirectoryName), filepath.Join(directory, stateGenerationsDirectoryName, catalog.Checkpoint))
	}
	fullBefore, err := inspectionStamp(paths)
	cacheable := stampErr == nil && err == nil && inspectionStampMatches(before, fullBefore)
	state, err := InspectSessionState(path)
	if err != nil {
		return state, err
	}
	after, stampErr := inspectionStamp(paths)
	// A stamp still inside its filesystem clock tick cannot show the next
	// change, so it is not reused until that change would be distinguishable.
	if cacheable && stampErr == nil && inspectionStampMatches(fullBefore, after) && inspectionStampSettled(readAt, after) {
		c.keep(path, stateInspectionEntry{state, after, time.Now()})
	}
	return state, nil
}

// take removes what is known about path, so that only an inspection that ends
// well puts it back. Sessions are inspected side by side; the files are read
// without the lock.
func (c *StateInspectionCache) take(path string) (stateInspectionEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cached, ok := c.entries[path]
	delete(c.entries, path)
	return cached, ok
}

func (c *StateInspectionCache) keep(path string, entry stateInspectionEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) > 4096 {
		c.entries = make(map[string]stateInspectionEntry)
	}
	c.entries[path] = entry
}

func inspectionStampSettled(readAt time.Time, stamp map[string]os.FileInfo) bool {
	infos := make([]os.FileInfo, 0, len(stamp))
	for _, info := range stamp {
		infos = append(infos, info)
	}
	return storage.MetadataSettled(readAt, infos...)
}

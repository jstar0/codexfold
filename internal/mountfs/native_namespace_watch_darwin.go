//go:build darwin

package mountfs

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jstar0/codexfold/internal/nsroots"
)

type nativeNamespaceSnapshotEntry struct {
	directory  bool
	objectID   string
	mode       fs.FileMode
	uid        uint32
	gid        uint32
	size       int64
	modTime    int64
	changeTime int64
}

type nativeNamespaceRefreshEntry struct {
	route     string
	directory bool
}

// nativeNamespaceFile is a native file or folder with a watch on it.
type nativeNamespaceFile struct {
	path       string
	descriptor int
	// What the watch is on. The path can lead to another file by now.
	objectID string
	entry    nativeNamespaceSnapshotEntry
	// The names in a folder when it was last read.
	names map[string]struct{}
}

// nativeNamespaceFiles are all native files and folders, each with a watch.
type nativeNamespaceFiles struct {
	root         string
	queue        int
	byPath       map[string]*nativeNamespaceFile
	byDescriptor map[int]*nativeNamespaceFile
}

// How long names that could not be refreshed wait for the next try.
var nativeNamespaceRefreshRetry = 5 * time.Second

func (f *Filesystem) WatchNativeNamespace(ctx context.Context) error {
	f.mu.RLock()
	root := f.nativeRoot
	f.mu.RUnlock()
	if root == "" {
		return nil
	}
	// A new native root may not have every namespace yet. Without these
	// directory watches, the first mounted mkdir and subsequent native writes
	// produce no event at all until the daemon is restarted.
	for _, namespace := range nsroots.Names() {
		if err := os.MkdirAll(filepath.Join(root, namespace), 0o700); err != nil {
			return fmt.Errorf("prepare native namespace %s: %w", namespace, err)
		}
	}
	files, err := openNativeNamespaceFiles(root)
	if err != nil {
		return err
	}
	defer files.close()
	pendingRefreshes := make(map[string]nativeNamespaceRefreshEntry)
	var retryRefresh time.Time
	f.bumpNamespaceVersion()
	events := make([]unix.Kevent_t, 64)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		timeout := unix.NsecToTimespec((500 * time.Millisecond).Nanoseconds())
		count, err := unix.Kevent(files.queue, nil, events, &timeout)
		if err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return fmt.Errorf("wait for native namespace event: %w", err)
		}
		directories, changed, err := files.take(events[:count], f.nativeInternalMutationSuppressed)
		if err != nil {
			return err
		}
		if len(directories) != 0 {
			for _, entry := range changed {
				pendingRefreshes[entry.route] = entry
			}
			f.bumpDirectoryGenerations(directories)
			f.bumpNamespaceVersion()
		}
		// A mount can be briefly unavailable while FSKit starts or remounts. The
		// names stay pending then, and the service goes on.
		if len(pendingRefreshes) != 0 && time.Now().After(retryRefresh) &&
			f.refreshPendingNames(ctx, root, pendingRefreshes) != nil {
			retryRefresh = time.Now().Add(nativeNamespaceRefreshRetry)
		}
	}
}

func openNativeNamespaceFiles(root string) (*nativeNamespaceFiles, error) {
	queue, err := unix.Kqueue()
	if err != nil {
		return nil, fmt.Errorf("create native namespace kqueue: %w", err)
	}
	n := &nativeNamespaceFiles{
		root: filepath.Clean(root), queue: queue,
		byPath: make(map[string]*nativeNamespaceFile), byDescriptor: make(map[int]*nativeNamespaceFile),
	}
	if _, err := n.lookAtRoot(); err != nil {
		n.close()
		return nil, err
	}
	return n, nil
}

func (n *nativeNamespaceFiles) lookAtRoot() ([]nativeNamespaceRefreshEntry, error) {
	info, err := os.Lstat(n.root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("native namespace root is not a plain directory")
	}
	return n.look(n.root, info)
}

func (n *nativeNamespaceFiles) close() {
	for descriptor := range n.byDescriptor {
		_ = unix.Close(descriptor)
	}
	_ = unix.Close(n.queue)
}

// take brings the files up to date after events, and returns the folders in
// which something changed and what is new or different. Only the folders that
// changed are read. internal says which files the service has just changed
// itself: nobody has to be told about those.
func (n *nativeNamespaceFiles) take(events []unix.Kevent_t, internal func(string) bool) ([]string, []nativeNamespaceRefreshEntry, error) {
	directories := make(map[string]struct{})
	changed := make(map[string]nativeNamespaceRefreshEntry)
	internalFiles := make(map[string]struct{})
	read := make(map[string]struct{})
	keep := func(entries []nativeNamespaceRefreshEntry) {
		for _, entry := range entries {
			changed[entry.route] = entry
		}
	}
	for _, event := range events {
		file, exists := n.byDescriptor[int(event.Ident)]
		if !exists {
			continue
		}
		if file.path == n.root {
			// Activation replaces the namespace directories after the daemon
			// has started.
			entries, err := n.lookAtRoot()
			if err != nil {
				return nil, nil, err
			}
			keep(entries)
			read[n.root] = struct{}{}
			for _, namespace := range nsroots.Names() {
				directories["/"+namespace] = struct{}{}
			}
			continue
		}
		route, ok := nativeNamespaceRoute(n.root, file.path)
		if !ok {
			continue
		}
		directory := file.entry.directory
		moved := event.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME) != 0
		if !directory {
			entry, exists, err := nativeNamespaceEntry(file.path)
			if err != nil {
				return nil, nil, fmt.Errorf("refresh native namespace entry %s: %w", route, err)
			}
			if exists && entry != file.entry {
				file.entry = entry
				changed[route] = nativeNamespaceRefreshEntry{route: route, directory: entry.directory}
			}
			if internal(file.path) {
				internalFiles[route] = struct{}{}
				continue
			}
		} else {
			directories[route] = struct{}{}
			read[file.path] = struct{}{}
		}
		if !directory || moved {
			directories[path.Dir(route)] = struct{}{}
		}
		if moved || event.Fflags&unix.NOTE_REVOKE != 0 {
			// The watch stays with the file and not with its name. Whatever has
			// the name now gets a watch of its own, even if the file system gave
			// it the number of the file that is gone.
			n.forget(file.path)
			read[filepath.Dir(file.path)] = struct{}{}
		}
	}
	names := make([]string, 0, len(read))
	for name := range read {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entries, err := n.read(name)
		if err != nil {
			return nil, nil, err
		}
		keep(entries)
	}
	routes := make([]string, 0, len(directories))
	for route := range directories {
		routes = append(routes, route)
	}
	entries := make([]nativeNamespaceRefreshEntry, 0, len(changed))
	for route, entry := range changed {
		if _, own := internalFiles[route]; !own {
			entries = append(entries, entry)
		}
	}
	return routes, entries, nil
}

// read looks at every name in one folder, and into the folders that are new.
// It returns what is new or different.
func (n *nativeNamespaceFiles) read(directory string) ([]nativeNamespaceRefreshEntry, error) {
	folder := n.byPath[directory]
	if folder == nil || !folder.entry.directory {
		return nil, nil
	}
	entries, err := os.ReadDir(directory)
	if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, unix.ENOTDIR) {
		return nil, fmt.Errorf("scan native namespace %s: %w", directory, err)
	}
	var changed []nativeNamespaceRefreshEntry
	before := folder.names
	folder.names = make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		name := filepath.Join(directory, entry.Name())
		route, ok := nativeNamespaceRoute(n.root, name)
		if !ok || !nativeNamespaceRefreshCandidate(route) {
			continue
		}
		info, err := entry.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			continue
		}
		folder.names[entry.Name()] = struct{}{}
		inside, err := n.look(name, info)
		if err != nil {
			return nil, err
		}
		changed = append(changed, inside...)
	}
	for name := range before {
		if _, exists := folder.names[name]; !exists {
			n.forget(filepath.Join(directory, name))
		}
	}
	return changed, nil
}

// look brings one name up to date. A name that leads to another file than
// before gets a new watch, and a new folder is read.
func (n *nativeNamespaceFiles) look(name string, info os.FileInfo) ([]nativeNamespaceRefreshEntry, error) {
	var changed []nativeNamespaceRefreshEntry
	note := func(entry nativeNamespaceSnapshotEntry) {
		if route, ok := nativeNamespaceRoute(n.root, name); ok && !nsroots.Is(route) {
			changed = append(changed, nativeNamespaceRefreshEntry{route: route, directory: entry.directory})
		}
	}
	before := n.byPath[name]
	if before != nil && before.entry.directory == info.IsDir() && before.objectID == fileObjectIdentity(info) {
		if entry := nativeNamespaceEntryFromInfo(info); entry != before.entry {
			before.entry = entry
			note(entry)
		}
		return changed, nil
	}
	n.forget(name)
	file, err := n.watch(name)
	if err != nil || file == nil {
		return nil, err
	}
	// Only from here on does a change come as an event.
	entry, exists, err := nativeNamespaceEntry(name)
	if err != nil {
		return nil, err
	}
	if !exists {
		// The folder it was in has changed since, so it is read once more.
		n.forget(name)
		return nil, nil
	}
	file.entry = entry
	if before == nil || before.entry != entry {
		note(entry)
	}
	if entry.directory {
		inside, err := n.read(name)
		if err != nil {
			return nil, err
		}
		changed = append(changed, inside...)
	}
	return changed, nil
}

// watch asks for the events of one file or folder. It returns nil if there is
// none any more.
func (n *nativeNamespaceFiles) watch(name string) (*nativeNamespaceFile, error) {
	descriptor, err := unix.Open(name, unix.O_EVTONLY|unix.O_CLOEXEC, 0)
	if errors.Is(err, unix.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	event := unix.Kevent_t{
		Ident: uint64(descriptor), Filter: unix.EVFILT_VNODE,
		Flags: unix.EV_ADD | unix.EV_ENABLE | unix.EV_CLEAR,
		Fflags: unix.NOTE_WRITE | unix.NOTE_EXTEND | unix.NOTE_DELETE | unix.NOTE_RENAME |
			unix.NOTE_ATTRIB | unix.NOTE_LINK | unix.NOTE_REVOKE,
	}
	var opened unix.Stat_t
	if _, err = unix.Kevent(n.queue, []unix.Kevent_t{event}, nil, nil); err == nil {
		err = unix.Fstat(descriptor, &opened)
	}
	if err != nil {
		_ = unix.Close(descriptor)
		return nil, err
	}
	file := &nativeNamespaceFile{
		path: name, descriptor: descriptor,
		objectID: fmt.Sprintf("native:%d:%d", opened.Dev, opened.Ino),
	}
	n.byPath[name] = file
	n.byDescriptor[descriptor] = file
	return file, nil
}

// forget ends the watch on a name and on everything below it.
func (n *nativeNamespaceFiles) forget(name string) {
	file := n.byPath[name]
	if file == nil {
		return
	}
	for inside := range file.names {
		n.forget(filepath.Join(name, inside))
	}
	_ = unix.Close(file.descriptor)
	delete(n.byDescriptor, file.descriptor)
	delete(n.byPath, name)
}

func nativeNamespaceEntry(name string) (nativeNamespaceSnapshotEntry, bool, error) {
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nativeNamespaceSnapshotEntry{}, false, nil
	}
	if err != nil {
		return nativeNamespaceSnapshotEntry{}, false, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nativeNamespaceSnapshotEntry{}, false, nil
	}
	return nativeNamespaceEntryFromInfo(info), true, nil
}

func nativeNamespaceEntryFromInfo(info os.FileInfo) nativeNamespaceSnapshotEntry {
	objectID := fileObjectIdentity(info)
	if objectID == "" {
		objectID = fmt.Sprintf("fallback:%d:%d", info.Size(), info.ModTime().UnixNano())
	}
	entry := nativeNamespaceSnapshotEntry{directory: info.IsDir(), objectID: objectID}
	if info.IsDir() {
		return entry
	}
	uid, gid, _, changeTime := fileOwnershipAndTimes(info)
	entry.mode = info.Mode()
	entry.uid = uid
	entry.gid = gid
	entry.size = info.Size()
	entry.modTime = info.ModTime().UnixNano()
	entry.changeTime = changeTime.UnixNano()
	return entry
}

func nativeNamespaceRefreshCandidate(route string) bool {
	if !canonicalNamespacePath(route) {
		return false
	}
	name := path.Base(route)
	return name != ".DS_Store" && !strings.HasPrefix(name, ".")
}

// refreshPendingNames hands on the names that are still there, folders first,
// and forgets the ones that are done.
func (f *Filesystem) refreshPendingNames(ctx context.Context, root string, pending map[string]nativeNamespaceRefreshEntry) error {
	f.mu.RLock()
	refresh := f.refreshNames
	f.mu.RUnlock()
	entries := make([]nativeNamespaceRefreshEntry, 0, len(pending))
	for route, entry := range pending {
		info, err := os.Lstat(nativePathFromRoot(root, route))
		if refresh == nil || !canonicalNamespacePath(route) || errors.Is(err, os.ErrNotExist) || err == nil && info.IsDir() != entry.directory {
			delete(pending, route)
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return nil
	}
	sortNativeNamespaceRefreshEntries(entries)
	routes := make([]string, len(entries))
	for index, entry := range entries {
		routes[index] = entry.route
	}
	// The mount can take long to answer. A service that stops does not wait.
	done := make(chan error, 1)
	go func() { done <- refresh(routes) }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case err := <-done:
		if err == nil {
			clear(pending)
		}
		return err
	}
}

func sortNativeNamespaceRefreshEntries(entries []nativeNamespaceRefreshEntry) {
	sort.Slice(entries, func(left int, right int) bool {
		leftDepth := strings.Count(entries[left].route, "/")
		rightDepth := strings.Count(entries[right].route, "/")
		if leftDepth != rightDepth {
			return leftDepth < rightDepth
		}
		if entries[left].directory != entries[right].directory {
			return entries[left].directory
		}
		return entries[left].route < entries[right].route
	})
}

func nativeNamespaceRoute(root string, nativePath string) (string, bool) {
	relative, err := filepath.Rel(filepath.Clean(root), filepath.Clean(nativePath))
	if err != nil || relative == ".." || relative == "." || filepath.IsAbs(relative) ||
		len(relative) > 3 && relative[:3] == ".."+string(filepath.Separator) {
		return "", false
	}
	route := "/" + filepath.ToSlash(relative)
	if !canonicalNamespacePath(route) {
		return "", false
	}
	return route, true
}

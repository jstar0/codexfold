package nfsmount

import (
	"context"
	"os"
	"sync"
	"syscall"
	"time"
)

// The protocol knows no open files: every read and write names the file only. So
// files are kept open for a while after each use, separately for reading and for
// writing, as a writer keeps the background work away from a file.
const (
	openIdle = 5 * time.Second
	maxOpen  = 128
)

type openKey struct {
	id    uint64
	write bool
}

type openFile struct {
	key    openKey
	handle uint64
	users  int
	used   time.Time
	gone   bool          // nobody new may use it
	closed chan struct{} // closed when it is released
}

type openFiles struct {
	files Files
	mu    sync.Mutex
	open  map[openKey]*openFile
	// written counts how often a file was opened for writing.
	written uint64
}

// use calls with for file id, which is at path, with an open handle.
func (o *openFiles) use(id uint64, path string, write bool, with func(handle uint64) syscall.Errno) syscall.Errno {
	file, errno := o.acquire(openKey{id, write}, path)
	if errno != 0 {
		return errno
	}
	errno = with(file.handle)
	o.mu.Lock()
	file.users--
	file.used = time.Now()
	last := file.gone && file.users == 0
	o.mu.Unlock()
	if last {
		if closed := o.release(file); errno == 0 && write {
			errno = closed
		}
	}
	return errno
}

func (o *openFiles) acquire(key openKey, path string) (*openFile, syscall.Errno) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for {
		if file := o.open[key]; file != nil {
			file.users++
			return file, 0
		}
		flags := os.O_RDONLY
		if key.write {
			flags = os.O_WRONLY
		}
		written := o.written
		o.mu.Unlock()
		handle, errno := o.files.Open(path, flags)
		o.mu.Lock()
		if errno != 0 {
			return nil, errno
		}
		// Another request was faster, or somebody began to write in the meantime and
		// put another file in its place.
		if o.open[key] != nil || !key.write && o.written != written {
			o.mu.Unlock()
			o.files.Release(handle)
			o.mu.Lock()
			continue
		}
		file := &openFile{key: key, handle: handle, users: 1, closed: make(chan struct{})}
		o.open[key] = file
		if key.write {
			o.written++
			// Opening for writing may put another file in its place.
			if reader := o.open[openKey{key.id, false}]; reader != nil {
				o.dropLocked(reader)
			}
		}
		return file, 0
	}
}

// add keeps a file that was just created open for writing.
func (o *openFiles) add(id, handle uint64) {
	key := openKey{id, true}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.open[key] = &openFile{key: key, handle: handle, used: time.Now(), closed: make(chan struct{})}
}

func (o *openFiles) release(file *openFile) syscall.Errno {
	defer close(file.closed)
	return o.files.Release(file.handle)
}

// dropLocked takes file out and waits until it is closed.
func (o *openFiles) dropLocked(file *openFile) {
	if o.open[file.key] == file {
		delete(o.open, file.key)
	}
	release := file.users == 0 && !file.gone
	file.gone = true
	o.mu.Unlock()
	defer o.mu.Lock()
	if release {
		o.release(file)
	} else {
		<-file.closed
	}
}

// drop closes file id before it is renamed or deleted. A program would have closed
// it by then, or macOS would have given it another name first.
func (o *openFiles) drop(id uint64) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, write := range []bool{false, true} {
		if file := o.open[openKey{id, write}]; file != nil {
			o.dropLocked(file)
		}
	}
}

func (o *openFiles) closeIdle(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			o.closeUnused(now)
		}
	}
}

func (o *openFiles) closeUnused(now time.Time) {
	o.mu.Lock()
	var unused []*openFile
	for _, file := range o.open {
		if file.users == 0 && (now.Sub(file.used) >= openIdle || len(o.open)-len(unused) > maxOpen) {
			unused = append(unused, file)
			file.gone = true
		}
	}
	for _, file := range unused {
		delete(o.open, file.key)
	}
	o.mu.Unlock()
	for _, file := range unused {
		o.release(file)
	}
}

func (o *openFiles) closeAll() {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, file := range o.open {
		delete(o.open, file.key)
		o.release(file)
	}
}

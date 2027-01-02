package nfsmount

import (
	"hash/fnv"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/mountid"
)

// Files is what is mounted. *mountfs.Filesystem is the one in use.
type Files interface {
	Getattr(name string) (mountfs.Attr, syscall.Errno)
	ReadDirEntries(name string) ([]mountfs.DirectoryEntry, syscall.Errno)
	Readlink(name string) (string, syscall.Errno)
	Open(name string, flags int) (uint64, syscall.Errno)
	Read(handle uint64, destination []byte, offset int64) (int, syscall.Errno)
	Write(handle uint64, data []byte, offset int64) (int, syscall.Errno)
	Fsync(handle uint64) syscall.Errno
	Release(handle uint64) syscall.Errno
	TruncatePath(name string, size int64) syscall.Errno
	SetAttributes(name string, request mountfs.SetAttrRequest) syscall.Errno
	Mkdir(name string, mode uint32) syscall.Errno
	Rmdir(name string) syscall.Errno
	Rename(oldName, newName string) syscall.Errno
	Link(oldName, newName string) syscall.Errno
	Unlink(name string) syscall.Errno
	StatFS() (fskitproto.StatFS, error)
}

type Options struct {
	// SocketPath is where the client of macOS connects.
	SocketPath string
	// NamesPath keeps the numbers of files while the service restarts.
	NamesPath string
	// Identity is the content of the file that tells this mount from others.
	Identity []byte
	// Activity counts what programs read and write. It may be nil.
	Activity *mountfs.IOActivityCounter
	// Recorder receives what went wrong. It may be nil.
	Recorder func(string)
}

func (o Options) record(message string) {
	if o.Recorder != nil {
		o.Recorder(message)
	}
}

// Results of an operation (RFC 1813, 2.6). Most are the numbers of errno.
const (
	errNotSame      = 10002
	errNotSupported = 10004
	errTooSmall     = 10005
)

const (
	typeFile      = 1
	typeDirectory = 2
	typeLink      = 5
)

const maxName = 255

type procedure func(request *decoder, reply *encoder)

type server struct {
	files      Files
	names      *names
	options    Options
	opened     *openFiles
	procedures map[uint32]map[uint32]procedure
	// moving is held while a file gets another name or none, so that no other
	// request uses the old one.
	moving sync.RWMutex
	// changing makes changes to one file follow each other. What a reply says
	// about before and after then belongs to that change alone.
	changing [64]sync.Mutex
	started  time.Time

	creatingMu sync.Mutex
	creating   map[uint64]uint64 // the mark of whoever created a file that must be new
}

// changesFolder has the procedures that do something else when they are done twice:
// create, mkdir, remove, rmdir, rename and link.
var changesFolder = map[uint32]bool{8: true, 9: true, 12: true, 13: true, 14: true, 15: true}

func newServer(files Files, names *names, options Options) (*server, error) {
	s := &server{
		files: files, names: names, options: options, started: time.Now(),
		opened: &openFiles{files: files, open: make(map[openKey]*openFile)}, creating: make(map[uint64]uint64),
	}
	s.procedures = map[uint32]map[uint32]procedure{
		programMount: {1: s.mount, 3: s.unmount, 4: s.unmount},
		programNFS: {
			1: s.getAttributes, 2: s.setAttributes, 3: s.lookup, 4: s.access, 5: s.readLink, 6: s.read, 7: s.write,
			8: s.create, 9: s.makeDirectory, 10: s.makeLink, 11: s.makeNode, 12: s.remove, 13: s.removeDirectory,
			14: s.rename, 15: s.link, 16: s.readDirectory, 17: s.readDirectoryPlus, 18: s.space, 19: s.limits,
			20: s.pathLimits, 21: s.commit,
		},
	}
	return s, nil
}

// file is one that a request names.
type file struct {
	id   uint64
	path string
}

func (f file) identity() bool { return f.path == "/"+mountid.Path }

func (s *server) file(request *decoder) (file, syscall.Errno) {
	id, name, ok := s.names.find(request.opaque(64))
	if !ok {
		return file{}, syscall.ESTALE
	}
	return file{id, name}, 0
}

// child reads a folder and a name in it.
func (s *server) child(request *decoder) (directory file, name string, errno syscall.Errno) {
	directory, errno = s.file(request)
	name = string(request.opaque(4096))
	switch {
	case errno != 0:
	case len(name) > maxName:
		errno = syscall.ENAMETOOLONG
	case name == "" || strings.ContainsAny(name, "/\x00"):
		errno = syscall.EINVAL
	}
	return directory, name, errno
}

func (s *server) attributes(f file) (mountfs.Attr, syscall.Errno) {
	if f.identity() {
		return mountfs.Attr{
			Mode: syscall.S_IFREG | 0o400, UID: uint32(os.Getuid()), GID: uint32(os.Getgid()),
			Size: int64(len(s.options.Identity)), ModTime: s.started, ChangeTime: s.started, AccessTime: s.started,
		}, 0
	}
	attribute, errno := s.files.Getattr(f.path)
	if errno == syscall.ENOENT {
		errno = syscall.ESTALE // whoever asks had it
	}
	return attribute, errno
}

func fileType(mode uint32) uint32 {
	switch mode & syscall.S_IFMT {
	case syscall.S_IFDIR:
		return typeDirectory
	case syscall.S_IFLNK:
		return typeLink
	default:
		return typeFile
	}
}

func (e *encoder) time(value time.Time) {
	e.uint32(uint32(value.Unix()))
	e.uint32(uint32(value.Nanosecond()))
}

func (s *server) putAttributes(reply *encoder, f file, a mountfs.Attr) {
	links := max(a.Names, 1)
	if fileType(a.Mode) == typeDirectory {
		links = 2
	}
	size := uint64(max(a.Size, 0))
	for _, value := range []uint32{fileType(a.Mode), a.Mode & 0o7777, links, a.UID, a.GID} {
		reply.uint32(value)
	}
	reply.uint64(size)
	reply.uint64((size + 4095) &^ 4095)
	reply.uint64(0) // no device
	reply.uint64(s.names.table)
	reply.uint64(f.id)
	reply.time(a.AccessTime)
	reply.time(a.ModTime)
	reply.time(a.ChangeTime)
}

// putAfter adds what the file is like now, if that is known.
func (s *server) putAfter(reply *encoder, f file) {
	a, errno := mountfs.Attr{}, syscall.ESTALE
	if f.id != 0 {
		a, errno = s.attributes(f)
	}
	reply.bool(errno == 0)
	if errno == 0 {
		s.putAttributes(reply, f, a)
	}
}

// change does something to a file, one after the other, and replies with the
// result and with what the file was like before and after.
func (s *server) change(reply *encoder, f file, do func(before mountfs.Attr) syscall.Errno) syscall.Errno {
	lock := &s.changing[f.id%uint64(len(s.changing))]
	lock.Lock()
	defer lock.Unlock()
	before, errno := s.attributes(f)
	known := errno == 0
	if known {
		errno = do(before)
	}
	s.status(reply, errno)
	s.putChange(reply, f, before, known)
	return errno
}

func (s *server) putChange(reply *encoder, f file, before mountfs.Attr, known bool) {
	reply.bool(known)
	if known {
		reply.uint64(uint64(max(before.Size, 0)))
		reply.time(before.ModTime)
		reply.time(before.ChangeTime)
	}
	s.putAfter(reply, f)
}

func (s *server) status(reply *encoder, errno syscall.Errno) {
	reply.busy = errno == syscall.EBUSY || errno == syscall.EAGAIN
	reply.uint32(result(errno))
}

func result(errno syscall.Errno) uint32 {
	switch errno {
	case 0:
		return 0
	case syscall.EPERM:
		return 1
	case syscall.ENOENT:
		return 2
	case syscall.EACCES:
		return 13
	case syscall.EEXIST:
		return 17
	case syscall.ENOTDIR:
		return 20
	case syscall.EISDIR:
		return 21
	case syscall.EINVAL:
		return 22
	case syscall.EFBIG:
		return 27
	case syscall.ENOSPC:
		return 28
	case syscall.EROFS:
		return 30
	case syscall.ENAMETOOLONG:
		return 63
	case syscall.ENOTEMPTY:
		return 66
	case syscall.EDQUOT:
		return 69
	case syscall.ESTALE:
		return 70
	case syscall.ENOSYS, syscall.ENOTSUP:
		return errNotSupported
	case syscall.EBUSY, syscall.EAGAIN:
		// The protocol has an answer for this, to come back later. macOS then asks
		// every 15 to 30 seconds, for as long as it takes, and the program waits.
		return 16
	default:
		return 5 // EIO
	}
}

func (s *server) mount(request *decoder, reply *encoder) {
	request.opaque(1024) // there is one folder only
	reply.uint32(0)
	reply.opaque(s.names.handle(rootID))
	reply.uint32(1)
	reply.uint32(1) // the client says who it is, nothing more
}

func (s *server) unmount(request *decoder, reply *encoder) {}

func (s *server) getAttributes(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	var a mountfs.Attr
	if errno == 0 {
		a, errno = s.attributes(f)
	}
	s.status(reply, errno)
	if errno == 0 {
		s.putAttributes(reply, f, a)
	}
}

// wanted is what a request wants the attributes of a file to be.
type wanted struct {
	mountfs.SetAttrRequest
	size    uint64
	hasSize bool
}

func (d *decoder) wanted() (w wanted) {
	now := time.Now()
	number := func(flag uint32, value *uint32) {
		if d.bool() {
			w.Valid |= flag
			*value = d.uint32()
		}
	}
	number(fskitproto.SetAttrMode, &w.Mode)
	number(fskitproto.SetAttrUID, &w.UID)
	number(fskitproto.SetAttrGID, &w.GID)
	if w.hasSize = d.bool(); w.hasSize {
		w.size = d.uint64()
	}
	when := func(flag uint32, value *time.Time) {
		switch d.uint32() {
		case 1:
			w.Valid |= flag
			*value = now
		case 2:
			w.Valid |= flag
			seconds, nanoseconds := d.uint32(), d.uint32()
			*value = time.Unix(int64(seconds), int64(nanoseconds))
		}
	}
	when(fskitproto.SetAttrAccessTime, &w.AccessTime)
	when(fskitproto.SetAttrModifyTime, &w.ModTime)
	return w
}

func (s *server) setAttributes(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	w := request.wanted()
	guarded := request.bool()
	var seconds, nanoseconds uint32
	if guarded {
		seconds, nanoseconds = request.uint32(), request.uint32()
	}
	if request.err != nil || errno != 0 {
		s.fail(reply, errno)
		return
	}
	lock := &s.changing[f.id%uint64(len(s.changing))]
	lock.Lock()
	defer lock.Unlock()
	before, errno := s.attributes(f)
	if errno != 0 {
		s.fail(reply, errno)
		return
	}
	if guarded && (seconds != uint32(before.ChangeTime.Unix()) || nanoseconds != uint32(before.ChangeTime.Nanosecond())) {
		reply.uint32(errNotSame)
	} else {
		s.status(reply, s.apply(f, w))
	}
	s.putChange(reply, f, before, true)
}

// fail replies that a change did not happen and that nothing is known of the file.
func (s *server) fail(reply *encoder, errno syscall.Errno) {
	s.status(reply, errno)
	reply.bool(false)
	reply.bool(false)
}

func (s *server) apply(f file, w wanted) syscall.Errno {
	if f.identity() {
		return syscall.EPERM
	}
	if w.hasSize {
		if w.size > 1<<62 {
			return syscall.EFBIG
		}
		// A reader may stand on what is cut off now.
		s.opened.drop(f.id)
		if errno := s.files.TruncatePath(f.path, int64(w.size)); errno != 0 {
			return errno
		}
	}
	if w.Valid == 0 {
		return 0
	}
	return s.files.SetAttributes(f.path, w.SetAttrRequest)
}

func (s *server) lookup(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	directory, name, errno := s.child(request)
	var found file
	var a mountfs.Attr
	if errno == 0 {
		found, a, errno = s.find(directory, name)
	}
	s.status(reply, errno)
	if errno == 0 {
		reply.opaque(s.names.handle(found.id))
		reply.bool(true)
		s.putAttributes(reply, found, a)
	}
	s.putAfter(reply, directory)
}

func (s *server) find(directory file, name string) (file, mountfs.Attr, syscall.Errno) {
	target := path.Join(directory.path, name) // also right for . and ..
	a, errno := s.attributes(file{path: target})
	if errno == syscall.ESTALE {
		s.names.removed(target) // it may have gone without us
		return file{}, a, syscall.ENOENT
	}
	if errno != 0 {
		return file{}, a, errno
	}
	return file{s.names.id(target), target}, a, 0
}

// Permissions that can be asked for.
const (
	accessRead    = 1
	accessLookup  = 2
	accessModify  = 4
	accessExtend  = 8
	accessDelete  = 16
	accessExecute = 32
)

func (s *server) access(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	asked := request.uint32()
	var a mountfs.Attr
	if errno == 0 {
		a, errno = s.attributes(f)
	}
	s.status(reply, errno)
	reply.bool(errno == 0)
	if errno != 0 {
		return
	}
	s.putAttributes(reply, f, a)
	// Only the owner gets as far as this.
	var allowed uint32
	if a.Mode&0o400 != 0 {
		allowed |= accessRead
	}
	if a.Mode&0o200 != 0 {
		allowed |= accessModify | accessExtend | accessDelete
	}
	if a.Mode&0o100 != 0 {
		allowed |= accessLookup | accessExecute
	}
	reply.uint32(asked & allowed)
}

func (s *server) readLink(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	var target string
	if errno == 0 {
		target, errno = s.files.Readlink(f.path)
	}
	s.status(reply, errno)
	s.putAfter(reply, f)
	if errno == 0 {
		reply.opaque([]byte(target))
	}
}

func (s *server) read(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	offset, count := request.uint64(), min(request.uint32(), maxTransfer)
	data := make([]byte, count)
	n := 0
	switch {
	case errno != 0:
	case offset > 1<<62:
		errno = syscall.EINVAL
	case f.identity():
		if offset < uint64(len(s.options.Identity)) {
			n = copy(data, s.options.Identity[offset:])
		}
	default:
		errno = s.opened.use(f.id, f.path, false, func(handle uint64) syscall.Errno {
			for n < len(data) {
				more, errno := s.files.Read(handle, data[n:], int64(offset)+int64(n))
				if errno != 0 {
					return errno
				}
				if more == 0 {
					break
				}
				n += more
			}
			return 0
		})
	}
	s.status(reply, errno)
	s.putAfter(reply, f)
	if errno != 0 {
		return
	}
	s.options.Activity.RecordRead(n)
	reply.uint32(uint32(n))
	reply.bool(n < len(data))
	reply.opaque(data[:n])
}

const (
	// onDisk says that the data would survive a loss of power.
	onDisk = 2
	// verifier would change if a new service could lack something that was written.
	// It never does, as every write is on the disk before the reply, also when macOS
	// asks for less. It has to be so: when the service ends after a write that is not
	// yet on the disk, macOS 27 may go on writing nothing for ever, in the kernel.
	verifier = 1
)

func (s *server) write(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	offset, count, _ := request.uint64(), request.uint32(), request.uint32()
	data := request.opaque(maxTransfer)
	if errno == 0 && request.err == nil && (int(count) > len(data) || offset > 1<<62) {
		errno = syscall.EINVAL
	}
	if errno != 0 || request.err != nil {
		s.fail(reply, errno)
		return
	}
	data = data[:count]
	errno = s.change(reply, f, func(mountfs.Attr) syscall.Errno {
		if f.identity() {
			return syscall.EROFS
		}
		return s.opened.use(f.id, f.path, true, func(handle uint64) syscall.Errno {
			for written := 0; written < len(data); {
				n, errno := s.files.Write(handle, data[written:], int64(offset)+int64(written))
				if errno != 0 {
					return errno
				}
				if n <= 0 {
					return syscall.EIO
				}
				written += n
			}
			return s.files.Fsync(handle)
		})
	})
	if errno != 0 {
		return
	}
	s.options.Activity.RecordWrite(len(data))
	reply.uint32(count)
	reply.uint32(onDisk)
	reply.uint64(verifier)
}

func (s *server) commit(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	if errno != 0 {
		s.fail(reply, errno)
		return
	}
	errno = s.change(reply, f, func(mountfs.Attr) syscall.Errno {
		if f.identity() {
			return 0
		}
		// Through any handle, as it is about the file, which may not be open for
		// writing any more.
		return s.opened.use(f.id, f.path, false, s.files.Fsync)
	})
	if errno == 0 {
		reply.uint64(verifier)
	}
}

// How a file is to be created.
const (
	createAny = iota
	createNew
	createMarked // new, and again from the same request
)

func (s *server) create(request *decoder, reply *encoder) {
	s.moving.Lock()
	defer s.moving.Unlock()
	directory, name, errno := s.child(request)
	how := request.uint32()
	var w wanted
	var mark uint64
	switch how {
	case createAny, createNew:
		w = request.wanted()
	case createMarked:
		mark = request.uint64()
	default:
		request.err = errShort
	}
	s.addChild(request, reply, directory, errno, func() (file, syscall.Errno) {
		found, _, errno := s.find(directory, name)
		switch {
		case errno == 0 && how == createAny:
			return found, s.apply(found, w)
		case errno == 0 && how == createMarked && s.markOf(found.id) == mark:
			return found, 0
		case errno == 0:
			return found, syscall.EEXIST
		case errno != syscall.ENOENT:
			return found, errno
		}
		target := path.Join(directory.path, name)
		handle, errno := s.files.Open(target, os.O_RDWR|os.O_CREATE|os.O_EXCL)
		if errno != 0 {
			return file{}, errno
		}
		created := file{s.names.id(target), target}
		// The first write is about to come, whatever the mode says.
		s.opened.add(created.id, handle)
		if how == createMarked {
			s.setMark(created.id, mark)
		}
		if w.Valid == 0 {
			return created, 0
		}
		return created, s.files.SetAttributes(target, w.SetAttrRequest)
	})
}

func (s *server) markOf(id uint64) uint64 {
	s.creatingMu.Lock()
	defer s.creatingMu.Unlock()
	return s.creating[id]
}

func (s *server) setMark(id, mark uint64) {
	s.creatingMu.Lock()
	defer s.creatingMu.Unlock()
	if len(s.creating) >= 1024 { // asked again within seconds, if at all
		clear(s.creating)
	}
	s.creating[id] = mark
}

// addChild replies to what puts something new into a folder.
func (s *server) addChild(request *decoder, reply *encoder, directory file, errno syscall.Errno, add func() (file, syscall.Errno)) {
	if errno != 0 || request.err != nil {
		s.fail(reply, errno)
		return
	}
	before, errno := s.attributes(directory)
	if errno != 0 {
		s.fail(reply, errno)
		return
	}
	added, errno := add()
	s.status(reply, errno)
	if errno == 0 {
		reply.bool(true)
		reply.opaque(s.names.handle(added.id))
		s.putAfter(reply, added)
	}
	s.putChange(reply, directory, before, true)
}

func (s *server) makeDirectory(request *decoder, reply *encoder) {
	s.moving.Lock()
	defer s.moving.Unlock()
	directory, name, errno := s.child(request)
	w := request.wanted()
	s.addChild(request, reply, directory, errno, func() (file, syscall.Errno) {
		target := path.Join(directory.path, name)
		if errno := s.files.Mkdir(target, w.Mode); errno != 0 {
			return file{}, lost(request, errno)
		}
		return file{s.names.id(target), target}, 0
	})
}

// lost is the reply to a request that another program was faster with: the new name
// is taken, or the old one is gone. macOS would take the true reason for the answer
// to a request that it had to send twice, and tell the program that it worked.
func lost(request *decoder, errno syscall.Errno) syscall.Errno {
	if !request.again && (errno == syscall.EEXIST || errno == syscall.ENOENT) {
		return syscall.EACCES
	}
	return errno
}

func (s *server) makeLink(request *decoder, reply *encoder) { s.fail(reply, syscall.ENOTSUP) }
func (s *server) makeNode(request *decoder, reply *encoder) { s.fail(reply, syscall.ENOTSUP) }

// link gives a file a second name. macOS cannot rename without overwriting here, so
// this is the only way to put a file in a place that has to be free.
func (s *server) link(request *decoder, reply *encoder) {
	s.moving.Lock()
	defer s.moving.Unlock()
	f, errno := s.file(request)
	to, name, toErrno := s.child(request)
	if errno == 0 {
		errno = toErrno
	}
	var before mountfs.Attr
	if errno == 0 && request.err == nil {
		before, errno = s.attributes(to)
	}
	if errno != 0 || request.err != nil {
		s.fail(reply, errno)
		reply.bool(false)
		return
	}
	s.opened.drop(f.id)
	errno = s.files.Link(f.path, path.Join(to.path, name))
	if errno == syscall.EEXIST {
		own, _ := s.attributes(f)
		_, there, _ := s.find(to, name)
		if request.again = own.ObjectID != "" && there.ObjectID == own.ObjectID; request.again {
			errno = 0 // it is this file that has the name
		}
	}
	s.status(reply, lost(request, errno))
	s.putAfter(reply, f)
	s.putChange(reply, to, before, true)
}

func (s *server) remove(request *decoder, reply *encoder) { s.take(request, reply, s.files.Unlink) }
func (s *server) removeDirectory(request *decoder, reply *encoder) {
	s.take(request, reply, s.files.Rmdir)
}

func (s *server) take(request *decoder, reply *encoder, remove func(string) syscall.Errno) {
	s.moving.Lock()
	defer s.moving.Unlock()
	directory, name, errno := s.child(request)
	if errno != 0 || request.err != nil {
		s.fail(reply, errno)
		return
	}
	s.change(reply, directory, func(mountfs.Attr) syscall.Errno {
		target := path.Join(directory.path, name)
		s.opened.drop(s.names.known(target))
		defer s.names.uncertain(target)()
		// If it is gone already, macOS tells the program that it worked. It is gone.
		errno := remove(target)
		if errno == 0 || errno == syscall.ENOENT {
			s.names.removed(target)
		}
		return errno
	})
}

func (s *server) rename(request *decoder, reply *encoder) {
	s.moving.Lock()
	defer s.moving.Unlock()
	from, oldName, errno := s.child(request)
	to, newName, toErrno := s.child(request)
	if errno == 0 {
		errno = toErrno
	}
	var fromBefore, toBefore mountfs.Attr
	if errno == 0 && request.err == nil {
		fromBefore, errno = s.attributes(from)
	}
	if errno == 0 && request.err == nil {
		toBefore, errno = s.attributes(to)
	}
	if errno != 0 || request.err != nil {
		s.fail(reply, errno)
		reply.bool(false)
		reply.bool(false)
		return
	}
	source, target := path.Join(from.path, oldName), path.Join(to.path, newName)
	s.opened.drop(s.names.known(source))
	s.opened.drop(s.names.known(target))
	settled := s.names.uncertain(source, target)
	errno = s.files.Rename(source, target)
	if errno == 0 && source != target {
		// Between two names of one file nothing happens, and both stay.
		if _, there := s.files.Getattr(source); there == syscall.ENOENT {
			s.names.renamed(source, target)
		}
	}
	settled()
	s.status(reply, lost(request, errno))
	s.putChange(reply, from, fromBefore, true)
	s.putChange(reply, to, toBefore, true)
}

// entry is one name in a listing. The place to go on after it comes from the name
// alone, so a listing stays right while files come and go, and when a new service
// goes on with it.
type entry struct {
	name   string
	cookie uint64
}

const firstCookie = 3 // after . and ..

func (s *server) entries(directory file, after uint64) ([]entry, syscall.Errno) {
	listed, errno := s.files.ReadDirEntries(directory.path)
	if errno != 0 {
		return nil, errno
	}
	entries := make([]entry, 0, len(listed)+3)
	add := func(name string, cookie uint64) {
		if cookie > after {
			entries = append(entries, entry{name, cookie})
		}
	}
	add(".", 1)
	add("..", 2)
	for _, one := range listed {
		add(one.Name, cookieOf(one.Name))
	}
	if directory.id == rootID {
		add(mountid.Path, cookieOf(mountid.Path))
	}
	slices.SortFunc(entries, func(a, b entry) int {
		if a.cookie != b.cookie {
			if a.cookie < b.cookie {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	return entries, 0
}

func cookieOf(name string) uint64 {
	hash := fnv.New64a()
	_, _ = hash.Write([]byte(name))
	return max(hash.Sum64()>>1, firstCookie)
}

func (s *server) readDirectory(request *decoder, reply *encoder)     { s.list(request, reply, false) }
func (s *server) readDirectoryPlus(request *decoder, reply *encoder) { s.list(request, reply, true) }

func (s *server) list(request *decoder, reply *encoder, plus bool) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	directory, errno := s.file(request)
	after := request.uint64()
	request.uint64() // the same for every listing
	limit := request.uint32()
	if plus {
		limit = request.uint32()
	}
	limit = min(limit, maxTransfer)
	var entries []entry
	if errno == 0 {
		entries, errno = s.entries(directory, after)
	}
	begin := len(reply.data)
	s.status(reply, errno)
	s.putAfter(reply, directory)
	if errno != 0 {
		return
	}
	reply.uint64(0)
	complete := true
	for index, one := range entries {
		size := len(reply.data)
		target := file{path: path.Join(directory.path, one.name)}
		var a mountfs.Attr
		attributesKnown := false
		if plus {
			a, errno = s.attributes(target)
			if errno == syscall.ESTALE {
				continue // gone since
			}
			attributesKnown = errno == 0
		}
		target.id = s.names.id(target.path)
		reply.bool(true)
		reply.uint64(target.id)
		reply.opaque([]byte(one.name))
		reply.uint64(one.cookie)
		if plus {
			reply.bool(attributesKnown)
			if attributesKnown {
				s.putAttributes(reply, target, a)
			}
			reply.bool(true)
			reply.opaque(s.names.handle(target.id))
		}
		if len(reply.data)-begin+8 > int(limit) {
			reply.data = reply.data[:size]
			if index == 0 {
				reply.data = reply.data[:begin]
				reply.uint32(errTooSmall)
				s.putAfter(reply, directory)
				return
			}
			complete = false
			break
		}
	}
	reply.bool(false)
	reply.bool(complete)
}

func (s *server) space(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	var space fskitproto.StatFS
	if errno == 0 {
		var err error
		if space, err = s.files.StatFS(); err != nil {
			errno = syscall.EIO
		}
	}
	s.status(reply, errno)
	s.putAfter(reply, f)
	if errno != 0 {
		return
	}
	reply.uint64(space.TotalBytes)
	reply.uint64(space.FreeBytes)
	reply.uint64(space.AvailableBytes)
	for range 3 {
		reply.uint64(1 << 32) // as many files as anyone wants
	}
	reply.uint32(0)
}

func (s *server) limits(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	s.status(reply, errno)
	s.putAfter(reply, f)
	if errno != 0 {
		return
	}
	for range 2 { // reading, then writing: at most, at best, in steps of
		reply.uint32(maxTransfer)
		reply.uint32(maxTransfer)
		reply.uint32(4096)
	}
	reply.uint32(1 << 16) // a listing at best
	reply.uint64(1 << 62) // the longest file
	reply.uint32(0)       // times are exact to
	reply.uint32(1)       // a nanosecond
	reply.uint32(2 | 8 | 16)
}

func (s *server) pathLimits(request *decoder, reply *encoder) {
	s.moving.RLock()
	defer s.moving.RUnlock()
	f, errno := s.file(request)
	s.status(reply, errno)
	s.putAfter(reply, f)
	if errno != 0 {
		return
	}
	reply.uint32(1) // no second names
	reply.uint32(maxName)
	reply.bool(true)  // longer names are refused
	reply.bool(true)  // only an administrator gives files away
	reply.bool(false) // upper and lower case differ
	reply.bool(true)
}

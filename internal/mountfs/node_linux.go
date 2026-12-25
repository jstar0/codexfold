package mountfs

import (
	"context"
	"fmt"
	"os"
	"path"
	"sync"
	"sync/atomic"
	"syscall"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"
	"golang.org/x/sys/unix"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/mountid"
)

// kernelView is a Filesystem as the Linux kernel sees it.
type kernelView struct {
	core     *Filesystem
	statRoot string
	activity *IOActivityCounter
	recorder func(string)
	nodes    atomic.Uint64

	numberMu sync.Mutex
	numbers  map[uint64]*kernelNode
}

// kernelNode is one file or folder the kernel knows. It stays the same one
// until the kernel renames or deletes it. Folding is neither: it changes where
// the bytes are kept and not the bytes, so programs that have the file open or
// remember its inode number notice nothing.
type kernelNode struct {
	fs.Inode
	view *kernelView

	childMu sync.Mutex
	seen    atomic.Pointer[Attr] // when the name was last looked up

	// A session has one writer, and any number of programs may open a file for
	// writing. All of them write through the same handle.
	writeMu   sync.Mutex
	writer    uint64
	writerFor int
}

var (
	_ fs.NodeLookuper      = (*kernelNode)(nil)
	_ fs.NodeGetattrer     = (*kernelNode)(nil)
	_ fs.NodeSetattrer     = (*kernelNode)(nil)
	_ fs.NodeReaddirer     = (*kernelNode)(nil)
	_ fs.NodeOpener        = (*kernelNode)(nil)
	_ fs.NodeCreater       = (*kernelNode)(nil)
	_ fs.NodeMkdirer       = (*kernelNode)(nil)
	_ fs.NodeUnlinker      = (*kernelNode)(nil)
	_ fs.NodeRmdirer       = (*kernelNode)(nil)
	_ fs.NodeRenamer       = (*kernelNode)(nil)
	_ fs.NodeReadlinker    = (*kernelNode)(nil)
	_ fs.NodeLinker        = (*kernelNode)(nil)
	_ fs.NodeSymlinker     = (*kernelNode)(nil)
	_ fs.NodeMknoder       = (*kernelNode)(nil)
	_ fs.NodeFsyncer       = (*kernelNode)(nil)
	_ fs.NodeStatfser      = (*kernelNode)(nil)
	_ fs.NodeGetxattrer    = (*kernelNode)(nil)
	_ fs.NodeSetxattrer    = (*kernelNode)(nil)
	_ fs.NodeListxattrer   = (*kernelNode)(nil)
	_ fs.NodeRemovexattrer = (*kernelNode)(nil)
	_ fs.NodeOnForgetter   = (*kernelNode)(nil)

	_ fs.FileReader   = (*kernelFile)(nil)
	_ fs.FileWriter   = (*kernelFile)(nil)
	_ fs.FileReleaser = (*kernelFile)(nil)
)

// path is where the node is now. A node that was deleted, or replaced by
// another file of its name, is nowhere; ESTALE makes the kernel look the name
// up again.
func (n *kernelNode) path() (string, syscall.Errno) {
	name := ""
	for at := n.EmbeddedInode(); !at.IsRoot(); {
		base, parent := at.Parent()
		if parent == nil {
			return "", syscall.ESTALE
		}
		name, at = "/"+base+name, parent
	}
	if name == "" {
		return "/", 0
	}
	return name, 0
}

func (n *kernelNode) pathOf(name string) (string, syscall.Errno) {
	folder, errno := n.path()
	if errno != 0 {
		return "", errno
	}
	return path.Join(folder, name), 0
}

// child is the node of a name in this folder that the core has just described.
func (n *kernelNode) child(ctx context.Context, name, at string, attribute Attr) *fs.Inode {
	n.childMu.Lock()
	defer n.childMu.Unlock()
	mode := attribute.Mode & syscall.S_IFMT
	if known := n.GetChild(name); known != nil && known.Mode() == mode {
		known.Operations().(*kernelNode).seen.Store(&attribute)
		return known
	}
	identity := attribute.ObjectID
	if identity == "" {
		identity = "path:" + at
	}
	node := &kernelNode{view: n.view}
	node.seen.Store(&attribute)
	// The generation is different for every node, so the kernel never takes a
	// new file for a deleted one that had its inode number.
	child := n.NewInode(ctx, node, fs.StableAttr{
		Mode: mode, Ino: n.view.number(node, identity), Gen: n.view.nodes.Add(1),
	})
	n.AddChild(name, child, true)
	return child
}

// number is the inode number of a node: the same whenever the kernel asks for
// the file again, unless another file has it. A folded file keeps the number of
// the ordinary file it was, which the disk soon gives to a new one, and programs
// take two files with one number for the same file.
func (v *kernelView) number(node *kernelNode, identity string) uint64 {
	v.numberMu.Lock()
	defer v.numberMu.Unlock()
	number := stableNativeFSKitNodeID(identity) &^ (1 << 63)
	for v.numbers[number] != nil {
		number++
	}
	v.numbers[number] = node
	return number
}

// OnForget gives the number back once the kernel has forgotten the node.
func (n *kernelNode) OnForget() {
	n.view.numberMu.Lock()
	defer n.view.numberMu.Unlock()
	if number := n.StableAttr().Ino; n.view.numbers[number] == n {
		delete(n.view.numbers, number)
	}
}

func (a Attr) toKernel(inode *fs.Inode, out *fuse.Attr) {
	out.Ino = inode.StableAttr().Ino
	out.Mode = a.Mode
	out.Nlink = 1
	out.Owner = fuse.Owner{Uid: a.UID, Gid: a.GID}
	out.Size = uint64(max(a.Size, 0))
	out.Blocks = (out.Size + 511) / 512
	out.Blksize = 4096
	out.SetTimes(&a.AccessTime, &a.ModTime, &a.ChangeTime)
}

func (n *kernelNode) isHealth(name string) bool { return n.IsRoot() && name == mountid.Path }

func (n *kernelNode) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if n.isHealth(name) {
		health := n.GetChild(name)
		if health == nil {
			return nil, syscall.ENOENT
		}
		var attribute fuse.AttrOut
		errno := health.Operations().(fs.NodeGetattrer).Getattr(ctx, nil, &attribute)
		out.Attr = attribute.Attr
		return health, errno
	}
	at, errno := n.pathOf(name)
	if errno != 0 {
		return nil, errno
	}
	attribute, errno := n.view.core.Getattr(at)
	if errno != 0 {
		return nil, errno
	}
	child := n.child(ctx, name, at, attribute)
	attribute.toKernel(child, &out.Attr)
	return child, 0
}

func (n *kernelNode) Getattr(_ context.Context, file fs.FileHandle, out *fuse.AttrOut) syscall.Errno {
	at, errno := n.path()
	var attribute Attr
	if errno == 0 {
		attribute, errno = n.view.core.Getattr(at)
	}
	links := uint32(1)
	if open, isOpen := file.(*kernelFile); isOpen && errno != 0 {
		attribute, errno = n.view.core.HandleAttr(open.id)
		links = 0
	}
	if seen := n.seen.Load(); errno == syscall.ESTALE && seen != nil {
		// Deleted or replaced since the kernel looked the name up, and before it
		// asked for this. An ordinary disk still knows the file then.
		attribute, errno = *seen, 0
		links = 0
	}
	if errno != 0 {
		return errno
	}
	attribute.toKernel(n.EmbeddedInode(), &out.Attr)
	out.Nlink = links
	return 0
}

func (n *kernelNode) Setattr(ctx context.Context, file fs.FileHandle, in *fuse.SetAttrIn, out *fuse.AttrOut) syscall.Errno {
	at, pathErrno := n.path()
	if size, changes := in.GetSize(); changes {
		writer, errno := n.acquireWriter()
		if errno == 0 {
			errno = n.view.core.Truncate(writer, int64(size))
			if closed := n.releaseWriter(); errno == 0 {
				errno = closed
			}
		}
		n.view.record("truncate", at, errno)
		if errno != 0 {
			return errno
		}
	}
	var request SetAttrRequest
	if mode, changes := in.GetMode(); changes {
		request.Valid, request.Mode = request.Valid|fskitproto.SetAttrMode, mode
	}
	if uid, changes := in.GetUID(); changes {
		request.Valid, request.UID = request.Valid|fskitproto.SetAttrUID, uid
	}
	if gid, changes := in.GetGID(); changes {
		request.Valid, request.GID = request.Valid|fskitproto.SetAttrGID, gid
	}
	if access, changes := in.GetATime(); changes {
		request.Valid, request.AccessTime = request.Valid|fskitproto.SetAttrAccessTime, access
	}
	if modified, changes := in.GetMTime(); changes {
		request.Valid, request.ModTime = request.Valid|fskitproto.SetAttrModifyTime, modified
	}
	if request.Valid != 0 {
		errno := pathErrno
		if errno == 0 {
			errno = n.view.core.SetAttributes(at, request)
		}
		n.view.record("setattr", at, errno)
		if errno != 0 {
			return errno
		}
	}
	return n.Getattr(ctx, file, out)
}

func (n *kernelNode) Readdir(context.Context) (fs.DirStream, syscall.Errno) {
	at, errno := n.path()
	if errno != 0 {
		return nil, errno
	}
	names, errno := n.view.core.ReadDirEntries(at)
	n.view.record("readdir", at, errno)
	if errno != 0 {
		return nil, errno
	}
	entries := make([]fuse.DirEntry, len(names))
	for index, entry := range names {
		entries[index] = fuse.DirEntry{Name: entry.Name, Mode: entry.Mode}
	}
	return fs.NewListDirStream(entries), 0
}

func (n *kernelNode) Open(_ context.Context, flags uint32) (fs.FileHandle, uint32, syscall.Errno) {
	at, errno := n.path()
	file := &kernelFile{node: n, writes: flags&syscall.O_ACCMODE != syscall.O_RDONLY}
	if file.writes {
		file.id, errno = n.acquireWriter()
	} else if errno == 0 {
		file.id, errno = n.view.core.Open(at, os.O_RDONLY)
	}
	n.view.record("open", at, errno)
	if errno != 0 {
		return nil, 0, errno
	}
	return file, 0, 0
}

func (n *kernelNode) acquireWriter() (uint64, syscall.Errno) {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	if n.writerFor == 0 {
		at, errno := n.path()
		if errno != 0 {
			return 0, errno
		}
		writer, errno := n.view.core.Open(at, os.O_RDWR)
		if errno != 0 {
			return 0, errno
		}
		n.writer = writer
	}
	n.writerFor++
	return n.writer, 0
}

// releaseWriter keeps the lock until the core has let go of the writer. The
// kernel reports a close only after the program has gone on, and the next open
// must not find the file still taken.
func (n *kernelNode) releaseWriter() syscall.Errno {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	n.writerFor--
	if n.writerFor > 0 {
		return 0
	}
	return n.view.core.Release(n.writer)
}

func (n *kernelNode) Create(ctx context.Context, name string, flags uint32, mode uint32, out *fuse.EntryOut) (*fs.Inode, fs.FileHandle, uint32, syscall.Errno) {
	at, errno := n.pathOf(name)
	if errno == 0 && n.IsRoot() {
		errno = syscall.EPERM
	}
	var created uint64
	if errno == 0 {
		created, errno = n.view.core.Open(at, os.O_RDWR|os.O_CREATE|int(flags)&(os.O_EXCL|os.O_TRUNC))
	}
	n.view.record("create", at, errno)
	if errno != 0 {
		return nil, nil, 0, errno
	}
	attribute, errno := n.withMode(at, mode)
	if errno != 0 {
		_ = n.view.core.Release(created)
		return nil, nil, 0, errno
	}
	child := n.child(ctx, name, at, attribute)
	attribute.toKernel(child, &out.Attr)
	return child, child.Operations().(*kernelNode).opened(created, flags), 0, 0
}

// opened is the file that was just created. Opening it again could fail: a
// program may write to the file it creates, also when it is read-only from then
// on.
func (n *kernelNode) opened(created uint64, flags uint32) *kernelFile {
	file := &kernelFile{node: n, id: created, writes: flags&syscall.O_ACCMODE != syscall.O_RDONLY}
	if !file.writes {
		return file
	}
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	if n.writerFor == 0 {
		n.writer = created
	} else { // someone else created and opened it at the same moment
		_ = n.view.core.Release(created)
		file.id = n.writer
	}
	n.writerFor++
	return file
}

// withMode gives a new file or folder the permissions the program asked for.
func (n *kernelNode) withMode(at string, mode uint32) (Attr, syscall.Errno) {
	attribute, errno := n.view.core.Getattr(at)
	if errno != 0 || attribute.Mode&0o777 == mode&0o777 {
		return attribute, errno
	}
	if errno := n.view.core.SetAttributes(at, SetAttrRequest{Valid: fskitproto.SetAttrMode, Mode: mode & 0o777}); errno != 0 {
		return Attr{}, errno
	}
	return n.view.core.Getattr(at)
}

func (n *kernelNode) Mkdir(ctx context.Context, name string, mode uint32, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	at, errno := n.pathOf(name)
	if errno == 0 {
		errno = n.view.core.Mkdir(at, mode)
	}
	n.view.record("mkdir", at, errno)
	if errno != 0 {
		return nil, errno
	}
	attribute, errno := n.withMode(at, mode)
	if errno != 0 {
		return nil, errno
	}
	child := n.child(ctx, name, at, attribute)
	attribute.toKernel(child, &out.Attr)
	return child, 0
}

func (n *kernelNode) Unlink(_ context.Context, name string) syscall.Errno {
	at, errno := n.pathOf(name)
	if errno == 0 && n.isHealth(name) {
		errno = syscall.EPERM
	}
	if errno == 0 {
		errno = n.view.core.Unlink(at)
	}
	n.view.record("unlink", at, errno)
	return errno
}

func (n *kernelNode) Rmdir(_ context.Context, name string) syscall.Errno {
	at, errno := n.pathOf(name)
	if errno == 0 {
		errno = n.view.core.Rmdir(at)
	}
	n.view.record("rmdir", at, errno)
	return errno
}

func (n *kernelNode) Rename(_ context.Context, name string, folder fs.InodeEmbedder, newName string, flags uint32) syscall.Errno {
	from, errno := n.pathOf(name)
	if errno != 0 {
		return errno
	}
	to, errno := folder.(*kernelNode).pathOf(newName)
	switch {
	case errno != 0:
	case flags&^unix.RENAME_NOREPLACE != 0:
		errno = syscall.EINVAL
	case flags&unix.RENAME_NOREPLACE != 0 && n.view.exists(to):
		errno = syscall.EEXIST
	default:
		errno = n.view.core.Rename(from, to)
	}
	n.view.record("rename", from, errno)
	return errno
}

func (n *kernelNode) Readlink(context.Context) ([]byte, syscall.Errno) {
	at, errno := n.path()
	if errno != 0 {
		return nil, errno
	}
	target, errno := n.view.core.Readlink(at)
	return []byte(target), errno
}

// The folders hold session files; other kinds are refused the way a file
// system that does not have them refuses them.

func (n *kernelNode) Link(context.Context, fs.InodeEmbedder, string, *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	return nil, syscall.EPERM
}

func (n *kernelNode) Symlink(context.Context, string, string, *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	return nil, syscall.EPERM
}

func (n *kernelNode) Mknod(context.Context, string, uint32, uint32, *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	return nil, syscall.EPERM
}

func (n *kernelNode) Fsync(_ context.Context, file fs.FileHandle, _ uint32) syscall.Errno {
	if open, isFile := file.(*kernelFile); isFile {
		return n.view.core.Fsync(open.id)
	}
	at, errno := n.path()
	if errno != 0 {
		return errno
	}
	return n.view.core.SyncDirectory(at)
}

func (n *kernelNode) Statfs(_ context.Context, out *fuse.StatfsOut) syscall.Errno {
	n.view.core.mu.RLock()
	root := n.view.core.nativeRoot
	n.view.core.mu.RUnlock()
	if root == "" {
		root = n.view.statRoot
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(root, &stat); err != nil {
		return errnoFor(err)
	}
	out.FromStatfsT(&stat)
	return 0
}

func (n *kernelNode) Getxattr(_ context.Context, attribute string, destination []byte) (uint32, syscall.Errno) {
	at, errno := n.path()
	if errno != 0 {
		return 0, errno
	}
	value, errno := n.view.core.GetXattr(at, attribute)
	if errno != 0 {
		return 0, n.view.withoutCarrier(at, errno, syscall.ENODATA)
	}
	return answer(destination, value)
}

func (n *kernelNode) Listxattr(_ context.Context, destination []byte) (uint32, syscall.Errno) {
	at, errno := n.path()
	if errno != 0 {
		return 0, errno
	}
	attributes, errno := n.view.core.ListXattrs(at)
	if errno != 0 {
		return 0, n.view.withoutCarrier(at, errno, 0)
	}
	var list []byte
	for _, attribute := range attributes {
		list = append(append(list, attribute...), 0)
	}
	return answer(destination, list)
}

// answer fills the buffer, or says how large it must be.
func answer(destination, value []byte) (uint32, syscall.Errno) {
	if len(destination) != 0 && len(destination) < len(value) {
		return uint32(len(value)), syscall.ERANGE
	}
	copy(destination, value)
	return uint32(len(value)), 0
}

func (n *kernelNode) Setxattr(_ context.Context, attribute string, value []byte, flags uint32) syscall.Errno {
	at, errno := n.path()
	if errno != 0 {
		return errno
	}
	policy := fskitproto.XattrAlwaysSet
	switch flags {
	case 0:
	case unix.XATTR_CREATE:
		policy = fskitproto.XattrMustCreate
	case unix.XATTR_REPLACE:
		policy = fskitproto.XattrMustReplace
	default:
		return syscall.EINVAL
	}
	return n.view.withoutCarrier(at, n.view.core.SetXattr(at, attribute, value, policy), syscall.ENOTSUP)
}

func (n *kernelNode) Removexattr(_ context.Context, attribute string) syscall.Errno {
	at, errno := n.path()
	if errno != 0 {
		return errno
	}
	return n.view.withoutCarrier(at, n.view.core.SetXattr(at, attribute, nil, fskitproto.XattrDelete), syscall.ENODATA)
}

// withoutCarrier replaces ENOENT for a folder that is known only from the
// folded files in it. It has nothing that could hold attributes, and "no such
// file" would make cp -a fail.
func (v *kernelView) withoutCarrier(at string, errno, instead syscall.Errno) syscall.Errno {
	if errno == syscall.ENOENT && v.exists(at) {
		return instead
	}
	return errno
}

func (v *kernelView) exists(at string) bool {
	_, errno := v.core.Getattr(at)
	return errno == 0
}

// record writes what was asked and never about which file.
func (v *kernelView) record(operation, at string, errno syscall.Errno) {
	if v.recorder != nil {
		v.recorder(fmt.Sprintf("%s root=%t errno=%d", operation, at == "/", int(errno)))
	}
}

// kernelFile is a file one program has open. The kernel keeps the pages it has
// read while the file is open and passes every write on at once.
type kernelFile struct {
	node   *kernelNode
	id     uint64
	writes bool
}

func (f *kernelFile) Read(_ context.Context, destination []byte, offset int64) (fuse.ReadResult, syscall.Errno) {
	n, errno := f.node.view.core.Read(f.id, destination, offset)
	if errno != 0 {
		f.node.view.record("read", "", errno)
		return nil, errno
	}
	f.node.view.activity.recordRead(n)
	return fuse.ReadResultData(destination[:n]), 0
}

func (f *kernelFile) Write(_ context.Context, data []byte, offset int64) (uint32, syscall.Errno) {
	n, errno := f.node.view.core.Write(f.id, data, offset)
	if errno != 0 && n <= 0 { // otherwise the program learns how much fitted
		f.node.view.record("write", "", errno)
		return 0, errno
	}
	f.node.view.activity.recordWrite(n)
	return uint32(n), 0
}

func (f *kernelFile) Release(context.Context) syscall.Errno {
	if f.writes {
		return f.node.releaseWriter()
	}
	return f.node.view.core.Release(f.id)
}

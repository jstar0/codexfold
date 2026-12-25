//go:build (darwin && fuse && cgo) || (linux && fuse && fuse3 && cgo)

package mountfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jstar0/codexfold/internal/buildid"
	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/winfsp/cgofuse/fuse"
)

type fuseFilesystem struct {
	fuse.FileSystemBase
	core          *Filesystem
	recorder      func(string)
	mountIdentity []byte
	statRoot      string
	mountReady    atomic.Bool
	activity      *IOActivityCounter
}

const healthHandle = ^uint64(0) - 1

func Available() bool { return true }

func (f *fuseFilesystem) Getattr(name string, stat *fuse.Stat_t, _ uint64) int {
	if cleanPath(name) == "/"+mountid.Path {
		if !f.mountReady.Load() {
			f.recordResult("getattr", name, -int(syscall.ENOENT))
			return -int(syscall.ENOENT)
		}
		stat.Mode = syscall.S_IFREG | 0o400
		stat.Size = int64(len(f.mountIdentity))
		stat.Nlink = 1
		stat.Blksize = 4096
		stat.Blocks = (stat.Size + 511) / 512
		stat.Uid, stat.Gid, _ = fuse.Getcontext()
		f.recordResult("getattr", name, 0)
		return 0
	}
	attribute, errno := f.core.Getattr(name)
	if errno != 0 {
		f.recordResult("getattr", name, -int(errno))
		return -int(errno)
	}
	stat.Mode = attribute.Mode
	stat.Size = attribute.Size
	stat.Nlink = 1
	stat.Blksize = 4096
	stat.Blocks = (attribute.Size + 511) / 512
	stat.Mtim = fuse.NewTimespec(attribute.ModTime)
	stat.Ctim = stat.Mtim
	stat.Atim = stat.Mtim
	stat.Uid, stat.Gid, _ = fuse.Getcontext()
	f.recordResult("getattr", name, 0)
	return 0
}

func (f *fuseFilesystem) Statfs(name string, stat *fuse.Statfs_t) int {
	f.core.mu.RLock()
	root := f.core.nativeRoot
	f.core.mu.RUnlock()
	if root == "" {
		root = f.statRoot
	}
	result := populateFilesystemStat(root, stat)
	f.recordResult("statfs", name, result)
	return result
}

func (f *fuseFilesystem) Mknod(name string, _ uint32, _ uint64) int {
	result := -int(syscall.ENOSYS)
	f.recordResult("mknod", name, result)
	return result
}

func (f *fuseFilesystem) Opendir(name string) (int, uint64) {
	f.record("opendir")
	if _, errno := f.core.ReadDir(name); errno != 0 {
		return -int(errno), ^uint64(0)
	}
	return 0, 0
}

func (f *fuseFilesystem) Readdir(name string, fill func(string, *fuse.Stat_t, int64) bool, _ int64, _ uint64) int {
	f.record("readdir")
	entries, errno := f.core.ReadDir(name)
	if errno != 0 {
		return -int(errno)
	}
	fill(".", nil, 0)
	fill("..", nil, 0)
	for _, entry := range entries {
		if !fill(entry, nil, 0) {
			break
		}
	}
	return 0
}

func (f *fuseFilesystem) Open(name string, flags int) (int, uint64) {
	if cleanPath(name) == "/"+mountid.Path {
		if !f.mountReady.Load() {
			return -int(syscall.ENOENT), ^uint64(0)
		}
		if flags&fuse.O_ACCMODE != fuse.O_RDONLY {
			return -int(syscall.EPERM), ^uint64(0)
		}
		return 0, healthHandle
	}
	translated := translateOpenFlags(flags)
	handle, errno := f.core.Open(name, translated)
	if errno == syscall.EBUSY && writableOpen(name, flags) {
		deadline := time.Now().Add(250 * time.Millisecond)
		for errno == syscall.EBUSY && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
			handle, errno = f.core.Open(name, translated)
		}
	}
	if errno != 0 {
		result := -int(errno)
		f.recordOpen("open", name, flags, translated, handle, result)
		return result, ^uint64(0)
	}
	f.recordOpen("open", name, flags, translated, handle, 0)
	return 0, handle
}

func (f *fuseFilesystem) Create(name string, flags int, _ uint32) (int, uint64) {
	translated := translateOpenFlags(flags) | os.O_CREATE
	handle, errno := f.core.Open(name, translated)
	if errno != 0 {
		result := -int(errno)
		f.recordOpen("create", name, flags, translated, handle, result)
		return result, ^uint64(0)
	}
	f.recordOpen("create", name, flags, translated, handle, 0)
	return 0, handle
}

func (f *fuseFilesystem) OpenEx(name string, info *fuse.FileInfo_t) int {
	result, handle := f.Open(name, info.Flags)
	if result == 0 {
		info.Fh = handle
		info.DirectIo = writableOpen(name, info.Flags)
		f.record(fmt.Sprintf("open_config kind=%s handle=%d direct_io=%t", operationKind(name), handle, info.DirectIo))
	}
	return result
}

func (f *fuseFilesystem) CreateEx(name string, _ uint32, info *fuse.FileInfo_t) int {
	result, handle := f.Create(name, info.Flags, 0o600)
	if result == 0 {
		info.Fh = handle
		info.DirectIo = writableOpen(name, info.Flags)
		f.record(fmt.Sprintf("create_config kind=%s handle=%d direct_io=%t", operationKind(name), handle, info.DirectIo))
	}
	return result
}

func (f *fuseFilesystem) Read(name string, destination []byte, offset int64, handle uint64) int {
	if handle == healthHandle {
		if offset < 0 || offset >= int64(len(f.mountIdentity)) {
			f.recordIO("read", name, handle, offset, len(destination), 0)
			return 0
		}
		n := copy(destination, f.mountIdentity[offset:])
		f.recordIO("read", name, handle, offset, len(destination), n)
		return n
	}
	n, errno := f.core.Read(handle, destination, offset)
	if errno != 0 {
		result := -int(errno)
		f.recordIO("read", name, handle, offset, len(destination), result)
		return result
	}
	f.activity.recordRead(n)
	f.recordIO("read", name, handle, offset, len(destination), n)
	return n
}

func (f *fuseFilesystem) Write(name string, data []byte, offset int64, handle uint64) int {
	n, errno := f.core.Write(handle, data, offset)
	if errno != 0 {
		result := -int(errno)
		f.recordIO("write", name, handle, offset, len(data), result)
		return result
	}
	f.activity.recordWrite(n)
	f.recordIO("write", name, handle, offset, len(data), n)
	return n
}

func (f *fuseFilesystem) Truncate(name string, size int64, handle uint64) int {
	var errno syscall.Errno
	if handle == 0 || handle == ^uint64(0) {
		errno = f.core.TruncatePath(name, size)
	} else {
		errno = f.core.Truncate(handle, size)
	}
	result := -int(errno)
	f.record(fmt.Sprintf("truncate kind=%s handle=%d size=%d result=%d", operationKind(name), handle, size, result))
	return result
}

func (f *fuseFilesystem) Flush(name string, handle uint64) int {
	if handle == healthHandle {
		f.recordHandleResult("flush", name, handle, 0)
		return 0
	}
	result := -int(f.core.Flush(handle))
	f.recordHandleResult("flush", name, handle, result)
	return result
}

func (f *fuseFilesystem) Fsync(name string, dataOnly bool, handle uint64) int {
	if handle == healthHandle {
		f.record(fmt.Sprintf("fsync kind=%s handle=%d datasync=%t result=0", operationKind(name), handle, dataOnly))
		return 0
	}
	result := -int(f.core.Fsync(handle))
	f.record(fmt.Sprintf("fsync kind=%s handle=%d datasync=%t result=%d", operationKind(name), handle, dataOnly, result))
	return result
}

func (f *fuseFilesystem) Release(name string, handle uint64) int {
	if handle == healthHandle {
		f.recordHandleResult("release", name, handle, 0)
		return 0
	}
	result := -int(f.core.Release(handle))
	f.recordHandleResult("release", name, handle, result)
	return result
}

func (f *fuseFilesystem) Mkdir(name string, mode uint32) int {
	result := -int(f.core.Mkdir(name, mode))
	f.recordResult("mkdir", name, result)
	return result
}

func (f *fuseFilesystem) Rmdir(name string) int {
	result := -int(syscall.ENOSYS)
	f.recordResult("rmdir", name, result)
	return result
}

func (f *fuseFilesystem) Link(oldName string, _ string) int {
	result := -int(syscall.ENOSYS)
	f.recordResult("link", oldName, result)
	return result
}

func (f *fuseFilesystem) Symlink(_ string, newName string) int {
	result := -int(syscall.ENOSYS)
	f.recordResult("symlink", newName, result)
	return result
}

func (f *fuseFilesystem) Readlink(name string) (int, string) {
	result := -int(syscall.ENOSYS)
	f.recordResult("readlink", name, result)
	return result, ""
}

func (f *fuseFilesystem) Rename(oldName string, newName string) int {
	result := -int(f.core.Rename(oldName, newName))
	f.recordResult("rename", oldName, result)
	return result
}

func (f *fuseFilesystem) Unlink(name string) int {
	result := -int(f.core.Unlink(name))
	f.recordResult("unlink", name, result)
	return result
}

func (f *fuseFilesystem) Access(name string, _ uint32) int {
	f.record("access")
	if cleanPath(name) == "/"+mountid.Path {
		return 0
	}
	_, errno := f.core.Getattr(name)
	return -int(errno)
}

func (f *fuseFilesystem) Chmod(name string, mode uint32) int {
	path, managed, errc := f.metadataPath(name)
	if errc != 0 {
		f.recordResult("chmod", name, errc)
		return errc
	}
	result := 0
	if !managed {
		result = unixResult(os.Chmod(path, os.FileMode(mode)&os.ModePerm))
	}
	f.recordResult("chmod", name, result)
	return result
}

func (f *fuseFilesystem) Chown(name string, uid uint32, gid uint32) int {
	path, managed, errc := f.metadataPath(name)
	if errc != 0 {
		f.recordResult("chown", name, errc)
		return errc
	}
	result := 0
	if !managed {
		result = unixResult(os.Chown(path, int(uid), int(gid)))
	}
	f.recordResult("chown", name, result)
	return result
}

func (f *fuseFilesystem) Utimens(name string, times []fuse.Timespec) int {
	path, managed, errc := f.metadataPath(name)
	if errc != 0 {
		f.recordResult("utimens", name, errc)
		return errc
	}
	result := 0
	if !managed {
		if len(times) != 2 {
			result = -int(syscall.EINVAL)
		} else {
			result = setFileTimes(path, times)
		}
	}
	f.recordResult("utimens", name, result)
	return result
}

func (f *fuseFilesystem) Setxattr(name string, attribute string, value []byte, flags int) int {
	policy := fskitproto.XattrAlwaysSet
	switch flags {
	case 0:
	case fuse.XATTR_CREATE:
		policy = fskitproto.XattrMustCreate
	case fuse.XATTR_REPLACE:
		policy = fskitproto.XattrMustReplace
	default:
		return -int(syscall.EINVAL)
	}
	errno := f.core.SetXattr(name, attribute, value, policy)
	if errno == syscall.ENOENT && f.visible(name) {
		errno = syscall.ENOTSUP
	}
	f.recordResult("setxattr", name, -int(errno))
	return -int(errno)
}

func (f *fuseFilesystem) Getxattr(name string, attribute string) (int, []byte) {
	value, errno := f.core.GetXattr(name, attribute)
	if errno == syscall.ENOENT && f.visible(name) {
		errno = xattrMissingErrno()
	}
	f.recordResult("getxattr", name, -int(errno))
	return -int(errno), value
}

func (f *fuseFilesystem) Listxattr(name string, fill func(string) bool) int {
	attributes, errno := f.core.ListXattrs(name)
	if errno == syscall.ENOENT && f.visible(name) {
		errno = 0
	}
	f.recordResult("listxattr", name, -int(errno))
	for _, attribute := range attributes {
		if !fill(attribute) {
			break
		}
	}
	return -int(errno)
}

func (f *fuseFilesystem) Removexattr(name string, attribute string) int {
	errno := f.core.SetXattr(name, attribute, nil, fskitproto.XattrDelete)
	if errno == syscall.ENOENT && f.visible(name) {
		errno = xattrMissingErrno()
	}
	f.recordResult("removexattr", name, -int(errno))
	return -int(errno)
}

// visible reports a name the mount shows. Some have no file of their own that
// could hold attributes: the health file, and a folder known only from the
// folded files in it. ENOENT for one of those makes cp -a fail.
func (f *fuseFilesystem) visible(name string) bool {
	if cleanPath(name) == "/"+mountid.Path {
		return f.mountReady.Load()
	}
	_, errno := f.core.Getattr(name)
	return errno == 0
}

func (f *fuseFilesystem) metadataPath(name string) (string, bool, int) {
	cleaned := cleanPath(name)
	if _, _, errno := f.core.sessionForPath(cleaned); errno == 0 {
		return "", true, 0
	}
	if native, ok := f.core.nativePath(cleaned); ok {
		return native, false, 0
	}
	return "", false, -int(syscall.ENOENT)
}

func unixResult(err error) int {
	if err == nil {
		return 0
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return -int(errno)
	}
	return -int(syscall.EIO)
}

func (f *fuseFilesystem) record(operation string) {
	if f.recorder != nil {
		f.recorder(operation)
	}
}

func (f *fuseFilesystem) recordResult(operation string, name string, result int) {
	f.record(fmt.Sprintf("%s kind=%s result=%d", operation, operationKind(name), result))
}

func (f *fuseFilesystem) recordOpen(operation string, name string, flags int, translated int, handle uint64, result int) {
	f.record(fmt.Sprintf("%s kind=%s flags=%#x translated=%#x handle=%d result=%d", operation, operationKind(name), flags, translated, handle, result))
}

func (f *fuseFilesystem) recordIO(operation string, name string, handle uint64, offset int64, bytes int, result int) {
	f.record(fmt.Sprintf("%s kind=%s handle=%d offset=%d bytes=%d result=%d", operation, operationKind(name), handle, offset, bytes, result))
}

func (f *fuseFilesystem) recordHandleResult(operation string, name string, handle uint64, result int) {
	f.record(fmt.Sprintf("%s kind=%s handle=%d result=%d", operation, operationKind(name), handle, result))
}

func operationKind(name string) string {
	kind := "other"
	base := filepath.Base(name)
	if strings.HasPrefix(base, "._") {
		kind = "appledouble"
	} else if base != "." && base != "/" {
		kind = "file"
	}
	return kind
}

func writableOpen(name string, flags int) bool {
	return operationKind(name) == "file" && flags&fuse.O_ACCMODE != fuse.O_RDONLY
}

func translateOpenFlags(flags int) int {
	translated := os.O_RDONLY
	switch flags & fuse.O_ACCMODE {
	case fuse.O_WRONLY:
		translated = os.O_WRONLY
	case fuse.O_RDWR:
		translated = os.O_RDWR
	}
	if flags&fuse.O_APPEND != 0 {
		translated |= os.O_APPEND
	}
	if flags&fuse.O_TRUNC != 0 {
		translated |= os.O_TRUNC
	}
	if flags&fuse.O_CREAT != 0 {
		translated |= os.O_CREATE
	}
	if flags&fuse.O_EXCL != 0 {
		translated |= os.O_EXCL
	}
	return translated
}

func mountHost(ctx context.Context, options HostOptions) (result error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = fmt.Errorf("%w: %v", ErrPrerequisite, recovered)
		}
	}()
	if err := validateFuseProvider(); err != nil {
		return fmt.Errorf("validate selected FUSE provider: %w", err)
	}
	buildSHA256 := options.BuildSHA256
	var err error
	if buildSHA256 == "" {
		buildSHA256, err = buildid.CurrentSHA256()
		if err != nil {
			return fmt.Errorf("hash mounted executable: %w", err)
		}
	}
	identity, err := mountid.New(buildSHA256)
	if err != nil {
		return fmt.Errorf("generate mount identity: %w", err)
	}
	statRoot := options.StorageRoot
	if statRoot == "" {
		statRoot = filepath.Dir(options.MountPoint)
	}
	filesystem := &fuseFilesystem{
		core:          options.Filesystem,
		recorder:      options.OperationRecorder,
		activity:      options.Activity,
		mountIdentity: []byte(identity),
		statRoot:      statRoot,
	}
	host := fuse.NewFileSystemHost(filesystem)
	backing, err := prepareMountedBacking(options.MountPoint)
	if err != nil {
		return fmt.Errorf("prepare mount backing permissions: %w", err)
	}
	backingClosed := false
	defer func() {
		if !backingClosed {
			_ = backing.Close()
		}
	}()
	arguments := []string{"-o", "fsname=codexfold", "-o", "default_permissions", "-o", "attr_timeout=0", "-o", "entry_timeout=0", "-o", "negative_timeout=0"}
	if options.Foreground {
		arguments = append(arguments, "-f")
	}
	if runtime.GOOS == "darwin" {
		arguments = append(arguments, "-o", "backend=nfs", "-o", "volname=CodexFold")
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = host.Unmount()
		case <-done:
		}
	}()
	policyContext, cancelPolicy := context.WithCancel(ctx)
	policyDone := make(chan error, 1)
	go func() {
		err := configureMountedFilesystem(policyContext, options.MountPoint)
		if err == nil {
			err = backing.Seal()
		}
		if err == nil {
			filesystem.mountReady.Store(true)
		} else {
			_ = host.Unmount()
		}
		policyDone <- err
	}()
	mounted := host.Mount(options.MountPoint, arguments)
	cancelPolicy()
	policyErr := <-policyDone
	backingErr := backing.Close()
	backingClosed = true
	close(done)
	if err := ctx.Err(); err != nil {
		return err
	}
	if !mounted {
		return errors.New("FUSE host exited without mounting")
	}
	if policyErr != nil {
		return fmt.Errorf("configure mounted filesystem: %w", policyErr)
	}
	if backingErr != nil {
		return fmt.Errorf("seal unmounted backing directory: %w", backingErr)
	}
	return ctx.Err()
}

//go:build !cgo

package mountfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"path"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/jstar0/codexfold/internal/buildid"
	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/junction"
	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/windows"
)

// The Windows mount. WinFsp hands every file operation to windowsHost, which
// passes it to HostOptions.Filesystem and returns the answer. Two things are
// decided here because only Windows needs them: error numbers are translated,
// and names are matched without regard to case.
//
// cgofuse loads WinFsp when a mount starts, so everything else works without
// it. Its cgo variant needs WinFsp's C headers instead, which is why this file
// is only built without cgo, as the release is.

// Available reports whether this build can mount.
func Available() bool { return true }

type windowsHost struct {
	fuse.FileSystemBase
	core     *Filesystem
	recorder func(string)
	identity []byte
	statRoot string
	// openFiles tells others which programs have a file open, and may be nil.
	// closed has what to do for each handle when it is closed.
	openFiles *mountid.OpenFiles
	closed    sync.Map
	// ready is set once Windows knows the mount by its volume name. Until then
	// the mount does not identify itself, so nothing takes it for usable.
	ready atomic.Bool
}

// identityHandle stands for the open mount identity file.
const identityHandle = ^uint64(0) - 1

const noHandle = ^uint64(0)

// mountHost serves options.Filesystem at options.MountPoint until ctx ends or
// the mount is removed. Mount has already checked the options.
func mountHost(ctx context.Context, options HostOptions) (result error) {
	defer func() {
		// cgofuse panics when it cannot load WinFsp.
		if recovered := recover(); recovered != nil {
			result = fmt.Errorf("the mount needs WinFsp, from https://winfsp.dev/rel/: %v", recovered)
		}
	}()
	build := options.BuildSHA256
	if build == "" {
		var err error
		if build, err = buildid.CurrentSHA256(); err != nil {
			return fmt.Errorf("hash mounted executable: %w", err)
		}
	}
	identity, err := mountid.New(build)
	if err != nil {
		return fmt.Errorf("generate mount identity: %w", err)
	}
	security, err := ownerOnlySecurity()
	if err != nil {
		return err
	}
	statRoot := options.StorageRoot
	if statRoot == "" {
		statRoot = options.MountPoint + `\..`
	}
	// WinFsp makes the mount point itself and takes it away again when this
	// process ends, however it ends. Mount has made the folder read-only, which
	// Windows does not remove. Remove only takes an empty one.
	if err := errors.Join(os.Chmod(options.MountPoint, 0o700), os.Remove(options.MountPoint)); err != nil {
		return fmt.Errorf("hand the mount point to WinFsp: %w", err)
	}

	filesystem := &windowsHost{
		core: options.Filesystem, recorder: options.OperationRecorder,
		identity: []byte(identity), statRoot: statRoot,
	}
	// Without the list nobody knows that a file is open, and nothing else changes.
	filesystem.openFiles, _ = mountid.ShareOpenFiles(options.MountPoint)
	end, err := mountid.Serve(mountid.Own{
		MountPoint: options.MountPoint, Identity: filesystem.ownIdentity, Lstat: filesystem.ownLstat,
	})
	if err != nil {
		return err
	}
	defer end()
	host := fuse.NewFileSystemHost(filesystem)
	host.SetCapCaseInsensitive(true)
	host.SetCapReaddirPlus(true)
	host.SetCapDeleteAccess(true)

	done := make(chan struct{})
	finish := sync.OnceFunc(func() { close(done) })
	defer finish()
	named := make(chan error, 1)
	failed := make(chan struct{})
	go func() {
		err := nameMount(options.MountPoint, done)
		if err == nil {
			filesystem.ready.Store(true)
			if options.Ready != nil {
				options.Ready()
			}
		} else {
			close(failed)
		}
		named <- err
	}()
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
		case <-failed:
		}
		// Unmount does nothing until the mount is up, so ask until it is gone.
		for {
			host.Unmount()
			select {
			case <-done:
				return
			case <-time.After(50 * time.Millisecond):
			}
		}
	}()

	// This spelling registers the mount with the Mount Manager of Windows. A
	// folder mounted without it can be read, but Windows cannot tell a program
	// the real path of a file in it, and Codex then refuses to resume a session.
	// Windows lets only administrators register one, unless WinFsp is set to do
	// it for them. There is no falling back to the other kind.
	mounted := host.Mount(`\\.\`+options.MountPoint, []string{
		"-o", "fstypename=" + windowsFilesystemName, "-o", "volname=CodexFold",
		// No listing may be answered from a cache, and no content: files change
		// underneath the mount when they are folded.
		"-o", "attr_timeout=0", "-o", "DirInfoTimeout=0", "-o", "VolumeInfoTimeout=0",
		// The size and times of a file, for as long as it is open. When a file is
		// deleted, a filter of Windows (bfs.sys) asks for them on the thread with
		// which this process reports the deletion, and waits. If WinFsp cannot
		// answer by itself, that takes another thread of this process. With all of
		// them waiting the mount freezes for good, and a process that is killed
		// just then never ends. Any limit that can run out leaves that open for
		// files that are held longer. -2 is the longest one, 49 days; -1 would also
		// keep content. The price is in TestWindowsMountShowsChangesToOpenFiles.
		"-o", "FileInfoTimeout=-2",
		"-o", "FileSecurity=" + security,
	})
	finish()
	nameErr := <-named
	if err := ctx.Err(); err != nil {
		return err
	}
	if !mounted {
		probe := options.MountPoint + ".probe"
		_, there := os.Lstat(options.MountPoint)
		made := os.Mkdir(probe, 0o700)
		_ = os.Remove(probe)
		fmt.Fprintln(os.Stderr, "BENCH mount point:", there, "another folder:", made)
		_ = os.Mkdir(probe, 0o700)
		linked := junction.Set(probe, `\??\`+filepath.Dir(options.MountPoint), "probe")
		_ = os.Remove(probe)
		made = os.Mkdir(probe, 0o700)
		name := make([]uint16, 64)
		volume, _ := windows.UTF16PtrFromString(`C:\`)
		named := windows.GetVolumeNameForVolumeMountPoint(volume, &name[0], uint32(len(name)))
		point, _ := windows.UTF16PtrFromString(probe + `\`)
		mounted := windows.SetVolumeMountPoint(point, &name[0])
		_ = windows.DeleteVolumeMountPoint(point)
		_ = os.Remove(probe)
		fmt.Fprintln(os.Stderr, "BENCH junction:", linked, "folder:", made, "volume:", named, "mount manager:", mounted)
		big := filepath.Join(filepath.VolumeName(options.MountPoint)+`\`, "System Volume Information")
		entries, err := os.ReadDir(big)
		fmt.Fprintln(os.Stderr, "BENCH", err)
		for _, entry := range entries {
			info, _ := entry.Info()
			fmt.Fprintln(os.Stderr, "BENCH", entry.Name(), info.Size())
		}
		return errors.New("WinFsp could not mount the filesystem; it needs administrator rights, or its MountUseMountmgrFromFSD setting, to register the mount with Windows")
	}
	// Ctrl+Break is how the service is asked to end. Once a mount was up, WinFsp
	// keeps it from this program and only ends the mount. So that is no error, and
	// whatever ended this mount, this process must not mount again: it would not
	// notice that it was asked to end.
	if nameErr != nil {
		return fmt.Errorf("%w: %w", ErrNeedsNewProcess, nameErr)
	}
	return nil
}

const windowsFilesystemName = "CodexFold"

// ownerOnlySecurity gives the mount the access a user profile has: the user,
// the system and administrators. WinFsp would otherwise derive it from the
// file mode, which on Windows says that everyone may read.
func ownerOnlySecurity() (string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("read the current user: %w", err)
	}
	sid := user.User.Sid.String()
	return "O:" + sid + "G:" + sid + "D:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;FA;;;" + sid + ")", nil
}

func (h *windowsHost) Getattr(name string, stat *fuse.Stat_t, _ uint64) int {
	answerAtFullSpeed()
	if h.isIdentity(name) {
		if !h.ready.Load() {
			return -fuse.ENOENT
		}
		stat.Mode, stat.Size, stat.Nlink = fuse.S_IFREG|0o400, int64(len(h.identity)), 1
		return 0
	}
	attribute, errno := h.core.Getattr(h.realName(name))
	if errno == 0 {
		fillStat(attribute, stat)
	}
	return h.answer("getattr", errno)
}

// ownIdentity and ownLstat answer this process, which must not go through its
// own mount; see mountid.Own.
func (h *windowsHost) ownIdentity() ([]byte, error) {
	if !h.ready.Load() {
		return nil, os.ErrNotExist
	}
	return h.identity, nil
}

func (h *windowsHost) ownLstat(relative string) (os.FileInfo, error) {
	name := path.Join("/", strings.ReplaceAll(relative, `\`, "/"))
	if !h.ready.Load() {
		return nil, &os.PathError{Op: "lstat", Path: name, Err: os.ErrNotExist}
	}
	return ownLstat(h.core, h.realName(name))
}

func fillStat(attribute Attr, stat *fuse.Stat_t) {
	stat.Mode = attribute.Mode
	stat.Size = attribute.Size
	stat.Nlink = 1
	stat.Blksize = 4096
	stat.Blocks = (attribute.Size + 511) / 512
	stat.Mtim = fuse.NewTimespec(attribute.ModTime)
	stat.Atim, stat.Ctim, stat.Birthtim = stat.Mtim, stat.Mtim, stat.Mtim
}

func (h *windowsHost) Statfs(_ string, stat *fuse.Statfs_t) int {
	root, err := windows.UTF16PtrFromString(h.statRoot)
	if err != nil {
		return h.answer("statfs", errnoFor(err))
	}
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(root, &available, &total, &free); err != nil {
		return h.answer("statfs", errnoFor(err))
	}
	const block = 4096
	stat.Bsize, stat.Frsize, stat.Namemax = block, block, 255
	stat.Blocks, stat.Bfree, stat.Bavail = total/block, free/block, available/block
	return h.answer("statfs", 0)
}

func (h *windowsHost) Opendir(name string) (int, uint64) {
	answerAtFullSpeed()
	_, errno := h.core.ReadDir(h.realName(name))
	return h.answer("opendir", errno), 0
}

func (h *windowsHost) Readdir(name string, fill func(string, *fuse.Stat_t, int64) bool, _ int64, _ uint64) int {
	answerAtFullSpeed()
	directory := h.realName(name)
	entries, errno := h.core.ReadDirEntries(directory)
	if errno != 0 {
		return h.answer("readdir", errno)
	}
	fill(".", nil, 0)
	fill("..", nil, 0)
	for _, entry := range entries {
		var stat fuse.Stat_t
		attribute, errno := h.core.Getattr(path.Join(directory, entry.Name))
		if errno == syscall.ENOENT {
			// Gone since the listing was made.
			continue
		}
		if errno != 0 {
			// It is there but cannot be read now, for example until the disk has
			// room again. Left out, it would look deleted. Windows wants a size
			// and a time in the listing, so they are empty; opening the file
			// reports the error.
			attribute = Attr{Mode: entry.Mode | 0o600, ModTime: time.Unix(0, 0)}
		}
		fillStat(attribute, &stat)
		if !fill(entry.Name, &stat, 0) {
			break
		}
	}
	return h.answer("readdir", 0)
}

func (h *windowsHost) Open(name string, flags int) (int, uint64) {
	if h.isIdentity(name) {
		if flags&fuse.O_ACCMODE != fuse.O_RDONLY {
			return -fuse.EACCES, noHandle
		}
		if !h.ready.Load() {
			return -fuse.ENOENT, noHandle
		}
		return 0, identityHandle
	}
	return h.open("open", name, openFlags(flags))
}

func (h *windowsHost) Create(name string, flags int, _ uint32) (int, uint64) {
	if h.isIdentity(name) {
		return -fuse.EACCES, noHandle
	}
	return h.open("create", name, openFlags(flags)|os.O_CREATE)
}

func (h *windowsHost) open(operation, name string, flags int) (int, uint64) {
	answerAtFullSpeed()
	real := h.realName(name)
	handle, errno := h.core.Open(real, flags)
	// Windows reports a closed file to its program before it tells the
	// filesystem, so a program that reopens a file can meet its own writer.
	// Closing puts what was written on the disk. On a busy disk that takes
	// seconds, so an open waits for as long as it does.
	const patience = 250 * time.Millisecond
	for deadline := time.Now().Add(patience); inUse(errno); handle, errno = h.core.Open(real, flags) {
		if h.core.waitForClosingWriter(real) {
			deadline = time.Now().Add(patience)
		} else if time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		} else {
			break
		}
	}
	if errno != 0 {
		return h.answer(operation, errno), noHandle
	}
	if h.openFiles != nil {
		_, _, pid := fuse.Getcontext()
		h.closed.Store(handle, h.openFiles.Opened(uint32(pid)))
	}
	return h.answer(operation, 0), handle
}

// inUse tells whether another open file is in the way. The filesystem says so
// with EBUSY for a folded file, Windows with an error of its own for any other.
func inUse(errno syscall.Errno) bool { return fuseResult(errno) == -fuse.EBUSY }

// openFlags translates the flags of an open. WinFsp may read through a handle
// that was opened only for writing, so that one can do both.
func openFlags(flags int) int {
	result := os.O_RDONLY
	if flags&fuse.O_ACCMODE != fuse.O_RDONLY {
		result = os.O_RDWR
	}
	for from, to := range map[int]int{fuse.O_APPEND: os.O_APPEND, fuse.O_TRUNC: os.O_TRUNC, fuse.O_CREAT: os.O_CREATE, fuse.O_EXCL: os.O_EXCL} {
		if flags&from != 0 {
			result |= to
		}
	}
	return result
}

func (h *windowsHost) Read(_ string, destination []byte, offset int64, handle uint64) int {
	answerAtFullSpeed()
	if handle == identityHandle {
		if offset < 0 || offset >= int64(len(h.identity)) {
			return 0
		}
		return copy(destination, h.identity[offset:])
	}
	n, errno := h.core.Read(handle, destination, offset)
	if errno != 0 {
		return h.answer("read", errno)
	}
	h.answer("read", 0)
	return n
}

func (h *windowsHost) Write(_ string, data []byte, offset int64, handle uint64) int {
	answerAtFullSpeed()
	n, errno := h.core.Write(handle, data, offset)
	if errno != 0 {
		return h.answer("write", errno)
	}
	h.answer("write", 0)
	return n
}

func (h *windowsHost) Truncate(name string, size int64, handle uint64) int {
	if handle == noHandle {
		return h.answer("truncate", h.core.TruncatePath(h.realName(name), size))
	}
	return h.answer("truncate", h.core.Truncate(handle, size))
}

func (h *windowsHost) Flush(_ string, handle uint64) int {
	if handle == identityHandle {
		return 0
	}
	return h.answer("flush", h.core.Flush(handle))
}

func (h *windowsHost) Fsync(_ string, _ bool, handle uint64) int {
	if handle == identityHandle {
		return 0
	}
	return h.answer("fsync", h.core.Fsync(handle))
}

func (h *windowsHost) Release(_ string, handle uint64) int {
	if handle == identityHandle {
		return 0
	}
	if closed, open := h.closed.LoadAndDelete(handle); open {
		defer closed.(func())()
	}
	return h.answer("release", h.core.Release(handle))
}

func (h *windowsHost) Mkdir(name string, mode uint32) int {
	return h.answer("mkdir", h.core.Mkdir(h.realName(name), mode))
}

func (h *windowsHost) Rmdir(name string) int {
	return h.answer("rmdir", h.core.Rmdir(h.realName(name)))
}

// Access is asked before a file is deleted. This is the only moment in which the
// program can still be told that it does not work.
func (h *windowsHost) Access(name string, mask uint32) int {
	if mask&fuse.DELETE_OK == 0 {
		return -fuse.ENOSYS
	}
	if h.isIdentity(name) {
		return -fuse.EACCES
	}
	return h.answer("can unlink", h.core.CanUnlink(h.realName(name)))
}

// Unlink is called when the program believes that the file is gone. So what
// passes, such as a note that another part of CodexFold holds, is waited for.
func (h *windowsHost) Unlink(name string) int {
	real := h.realName(name)
	errno := h.core.Unlink(real)
	for deadline := time.Now().Add(toldDeletedPatience); errno != 0 && errno != syscall.ENOENT && time.Now().Before(deadline); {
		time.Sleep(20 * time.Millisecond)
		errno = h.core.Unlink(real)
	}
	return h.answer("unlink", errno)
}

// toldDeletedPatience is how long a deletion is tried again that a program
// takes for done. Clearing away one deleted session takes about half a second.
var toldDeletedPatience = 10 * time.Second

func (h *windowsHost) Rename(oldName string, newName string) int {
	from, to := h.realName(oldName), h.realName(newName)
	if from == to {
		// Only the case changes. Keep the name the file has.
		_, errno := h.core.Getattr(from)
		return h.answer("rename", errno)
	}
	return h.answer("rename", h.core.Rename(from, to))
}

func (h *windowsHost) Utimens(name string, times []fuse.Timespec) int {
	if len(times) != 2 {
		return -fuse.EINVAL
	}
	return h.answer("utimens", h.core.SetAttributes(h.realName(name), SetAttrRequest{
		Valid:      fskitproto.SetAttrAccessTime | fskitproto.SetAttrModifyTime,
		AccessTime: times[0].Time(), ModTime: times[1].Time(),
	}))
}

// Getpath tells Windows how a name is really spelled.
func (h *windowsHost) Getpath(name string, _ uint64) (int, string) {
	if h.isIdentity(name) {
		return 0, "/" + mountid.Path
	}
	return 0, h.realName(name)
}

func (h *windowsHost) isIdentity(name string) bool {
	return strings.EqualFold(cleanPath(name), "/"+mountid.Path)
}

// realName returns name in the spelling its file has. Programs on Windows may
// spell a path in any case, but the filesystem knows a folded file by its exact
// name. Taken literally, another spelling would miss the folded file and reach
// the original underneath it, which is out of date after the first write.
func (h *windowsHost) realName(name string) string {
	cleaned := cleanPath(name)
	if cleaned == "" || cleaned == "/" {
		return cleaned
	}
	h.core.mu.RLock()
	_, managed := h.core.paths[cleaned]
	_, directory := h.core.directories[cleaned]
	root := h.core.nativeRoot
	h.core.mu.RUnlock()
	if managed || directory {
		return cleaned
	}
	if root != "" {
		if real, ok := spellingOnDisk(nativePathFromRoot(root, cleaned), strings.Count(cleaned, "/")); ok {
			return real
		}
	}
	real := path.Join(h.realName(path.Dir(cleaned)), path.Base(cleaned))
	h.core.mu.RLock()
	defer h.core.mu.RUnlock()
	for candidate := range h.core.paths {
		if strings.EqualFold(candidate, real) {
			return candidate
		}
	}
	for candidate := range h.core.directories {
		if strings.EqualFold(candidate, real) {
			return candidate
		}
	}
	return real
}

// spellingOnDisk returns the last depth elements of nativePath as they are
// spelled on disk, or false when there is no such file.
func spellingOnDisk(nativePath string, depth int) (string, bool) {
	pointer, err := windows.UTF16PtrFromString(nativePath)
	if err != nil {
		return "", false
	}
	handle, err := windows.CreateFile(pointer, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return "", false
	}
	defer windows.CloseHandle(handle)
	buffer := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, unsafe.SliceData(buffer), uint32(len(buffer)), 0)
		if err != nil {
			return "", false
		}
		if int(n) < len(buffer) {
			break
		}
		buffer = make([]uint16, n+1)
	}
	elements := strings.Split(windows.UTF16ToString(buffer), `\`)
	if len(elements) <= depth {
		return "", false
	}
	return "/" + strings.Join(elements[len(elements)-depth:], "/"), true
}

func (h *windowsHost) answer(operation string, errno syscall.Errno) int {
	result := fuseResult(errno)
	if h.recorder != nil {
		h.recorder(fmt.Sprintf("%s result=%d", operation, result))
	}
	return result
}

// fuseResult translates an error number. The filesystem returns Go's numbers
// and those of Windows calls; WinFsp expects the ones of a C library.
func fuseResult(errno syscall.Errno) int {
	switch errno {
	case 0:
		return 0
	case syscall.EPERM:
		return -fuse.EPERM
	case syscall.ENOENT, windows.ERROR_PATH_NOT_FOUND, windows.ERROR_INVALID_NAME, windows.ERROR_DELETE_PENDING:
		return -fuse.ENOENT
	case syscall.EACCES, windows.ERROR_ACCESS_DENIED, windows.ERROR_PRIVILEGE_NOT_HELD:
		return -fuse.EACCES
	case syscall.EBUSY, windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION:
		return -fuse.EBUSY
	case syscall.EEXIST, windows.ERROR_FILE_EXISTS, windows.ERROR_ALREADY_EXISTS:
		return -fuse.EEXIST
	case syscall.EINVAL, windows.ERROR_INVALID_PARAMETER, windows.ERROR_NEGATIVE_SEEK:
		return -fuse.EINVAL
	case windows.ERROR_DIRECTORY:
		return -fuse.ENOTDIR
	case syscall.EISDIR:
		return -fuse.EISDIR
	case syscall.ENOTEMPTY, windows.ERROR_DIR_NOT_EMPTY:
		return -fuse.ENOTEMPTY
	case syscall.ENOSPC, windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL, windows.ERROR_DISK_QUOTA_EXCEEDED:
		return -fuse.ENOSPC
	case syscall.EBADF, windows.ERROR_INVALID_HANDLE:
		return -fuse.EBADF
	case syscall.EROFS, windows.ERROR_WRITE_PROTECT:
		return -fuse.EROFS
	case syscall.ENOSYS, windows.ERROR_CALL_NOT_IMPLEMENTED:
		return -fuse.ENOSYS
	case syscall.ENOTSUP, syscall.EOPNOTSUPP, windows.ERROR_NOT_SUPPORTED:
		return -fuse.ENOTSUP
	case syscall.EINTR:
		return -fuse.EINTR
	case syscall.EAGAIN:
		return -fuse.EAGAIN
	case syscall.EFBIG:
		return -fuse.EFBIG
	case syscall.ENAMETOOLONG, windows.ERROR_FILENAME_EXCED_RANGE:
		return -fuse.ENAMETOOLONG
	case syscall.EMFILE, windows.ERROR_TOO_MANY_OPEN_FILES:
		return -fuse.EMFILE
	default:
		return -fuse.EIO
	}
}

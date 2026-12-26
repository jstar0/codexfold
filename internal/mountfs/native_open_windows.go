package mountfs

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"

	"github.com/jstar0/codexfold/internal/replacefile"
)

// openNative opens a file that is not folded so that it can still be renamed
// and deleted, as Codex does when it archives a session it has open. A file
// opened by os.OpenFile stays where it is until it is closed.
func openNative(path string, flags int) (*os.File, error) {
	fail := func(err error) (*os.File, error) { return nil, &os.PathError{Op: "open", Path: path, Err: err} }
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	access := uint32(windows.GENERIC_READ)
	if flags&(os.O_WRONLY|os.O_RDWR) != 0 {
		access |= windows.GENERIC_WRITE
	}
	creation := uint32(windows.OPEN_EXISTING)
	switch {
	case flags&(os.O_CREATE|os.O_EXCL) == os.O_CREATE|os.O_EXCL:
		creation = windows.CREATE_NEW
	case flags&os.O_CREATE != 0:
		creation = windows.OPEN_ALWAYS
	}
	handle, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, creation, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return fail(err)
	}
	file := os.NewFile(uintptr(handle), path)
	if flags&os.O_TRUNC != 0 {
		if err := file.Truncate(0); err != nil {
			_ = file.Close()
			return fail(err)
		}
	}
	return file, nil
}

// renameNative gives a file that is not folded another name. One that is still
// open under that name does not keep it.
func renameNative(source, target string) error {
	err := os.Rename(source, target)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return replacefile.Replace(source, target)
	}
	return err
}

var reOpenFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

// syncNative syncs a file that is not folded. A sync is about the file, but
// Windows allows it only through a handle that may write, so one that was
// opened for reading asks for a second handle to the same file.
func syncNative(file *os.File) error {
	err := file.Sync()
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return err
	}
	handle, _, err := reOpenFile.Call(file.Fd(), windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0)
	if windows.Handle(handle) == windows.InvalidHandle {
		return &os.PathError{Op: "sync", Path: file.Name(), Err: err}
	}
	defer windows.CloseHandle(windows.Handle(handle))
	return windows.FlushFileBuffers(windows.Handle(handle))
}

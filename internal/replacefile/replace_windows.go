// Package replacefile replaces a file while others read it. Every system can do
// that except Windows, where it takes a rename that leaves the old file to those
// who have it open, and readers who allow it.
package replacefile

import (
	"errors"
	"io"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// patience is how long to wait for a program that opened the file without
// letting others replace it, such as a virus scanner.
const patience = 2 * time.Second

// Replace puts source in the place of target in one step and has it on disk when
// it returns. Who has target open keeps reading the old file.
func Replace(source, target string) error {
	err := WhileBusy(func() error { return replace(source, target) })
	if err != nil {
		return &os.LinkError{Op: "replace", Old: source, New: target, Err: err}
	}
	return nil
}

// Read reads a file without keeping others from replacing it.
func Read(path string) ([]byte, error) {
	file, err := Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(file)
}

// Open opens a file to read without keeping others from replacing it.
func Open(path string) (*os.File, error) {
	var file *os.File
	err := WhileBusy(func() error {
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return err
		}
		handle, err := windows.CreateFile(name, windows.GENERIC_READ, shareAll, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err != nil {
			return err
		}
		file = os.NewFile(uintptr(handle), path)
		return nil
	})
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return file, nil
}

// Move renames a file or a folder. Windows does not rename a folder while a file
// in it is open, or a file that something reads, so Move waits for them.
func Move(source, target string) error {
	return WhileBusy(func() error { return os.Rename(source, target) })
}

// MoveNew is Move for a name that must be free. It never replaces anything.
func MoveNew(source, target string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	if err := WhileBusy(func() error { return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH) }); err != nil {
		return &os.LinkError{Op: "rename", Old: source, New: target, Err: err}
	}
	return nil
}

// Remove deletes a file. Who opened it with Open keeps reading it.
func Remove(path string) error {
	return WhileBusy(func() error { return os.Remove(path) })
}

const shareAll = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

// WhileBusy tries again for a moment while another program keeps the file to
// itself, or while the file is just being replaced or deleted.
func WhileBusy(attempt func() error) error {
	deadline := time.Now().Add(patience)
	for wait := time.Millisecond; ; wait = min(2*wait, 50*time.Millisecond) {
		err := attempt()
		busy := errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
		if !busy || time.Now().After(deadline) {
			return err
		}
		time.Sleep(wait)
	}
}

func replace(source, target string) error {
	sourceName, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	targetName, err := windows.UTF16FromString(target)
	if err != nil {
		return err
	}
	open := func(access uint32) (windows.Handle, error) {
		return windows.CreateFile(sourceName, access, shareAll, nil, windows.OPEN_EXISTING,
			windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	}
	written, err := open(windows.GENERIC_WRITE)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(written)
	// Who does not use Read cannot open the file while this one is open, so it
	// is closed before the flush, which takes longer.
	renamed, err := open(windows.DELETE)
	if err != nil {
		return err
	}
	err = renameOver(renamed, targetName)
	if closeErr := windows.CloseHandle(renamed); err == nil {
		err = closeErr
	}
	if errors.Is(err, windows.ERROR_INVALID_PARAMETER) || errors.Is(err, windows.ERROR_NOT_SUPPORTED) || errors.Is(err, windows.ERROR_INVALID_FUNCTION) {
		// A disk that is not NTFS, such as exFAT, only has the older rename.
		return windows.MoveFileEx(sourceName, &targetName[0], windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
	}
	if err != nil {
		return err
	}
	return windows.FlushFileBuffers(written)
}

func renameOver(file windows.Handle, target []uint16) error {
	// FILE_RENAME_INFO. The name ends in a zero that its length does not count.
	type renameInfo struct {
		Flags          uint32
		RootDirectory  windows.Handle
		FileNameLength uint32
		FileName       [1]uint16
	}
	offset := unsafe.Offsetof(renameInfo{}.FileName)
	// Eight-byte elements keep the header aligned.
	buffer := make([]uint64, (max(offset+uintptr(len(target)*2), unsafe.Sizeof(renameInfo{}))+7)/8)
	info := (*renameInfo)(unsafe.Pointer(&buffer[0]))
	info.Flags = windows.FILE_RENAME_REPLACE_IF_EXISTS | windows.FILE_RENAME_POSIX_SEMANTICS
	info.FileNameLength = uint32((len(target) - 1) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buffer[0]), offset)), len(target)), target)
	return windows.SetFileInformationByHandle(file, windows.FileRenameInfoEx, (*byte)(unsafe.Pointer(&buffer[0])), uint32(len(buffer)*8))
}

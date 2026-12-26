package vfs

import (
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

func sessionDeletionRenameNoReplace(store *sessionDeletionStoreRoot, source string, target string) error {
	sourceRelative, err := store.relative(source)
	if err != nil {
		return err
	}
	targetRelative, err := store.relative(target)
	if err != nil {
		return err
	}
	sourceParent, err := store.root.Open(filepath.Dir(sourceRelative))
	if err != nil {
		return err
	}
	defer sourceParent.Close()
	targetParent, err := store.root.Open(filepath.Dir(targetRelative))
	if err != nil {
		return err
	}
	defer targetParent.Close()

	name, err := windows.NewNTUnicodeString(filepath.Base(sourceRelative))
	if err != nil {
		return err
	}
	attributes := windows.OBJECT_ATTRIBUTES{RootDirectory: windows.Handle(sourceParent.Fd()), ObjectName: name}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	var file windows.Handle
	var status windows.IO_STATUS_BLOCK
	if err := windows.NtCreateFile(&file, windows.DELETE|windows.SYNCHRONIZE, &attributes, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_OPEN,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_OPEN_FOR_BACKUP_INTENT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0); err != nil {
		return ntError(err)
	}
	defer windows.CloseHandle(file)

	newName, err := windows.UTF16FromString(filepath.Base(targetRelative))
	if err != nil {
		return err
	}
	newName = newName[:len(newName)-1]
	// FILE_RENAME_INFORMATION. ReplaceIfExists stays zero: NTFS then fails
	// when the target exists, as one step with the rename.
	type renameInformation struct {
		ReplaceIfExists uint32
		RootDirectory   windows.Handle
		FileNameLength  uint32
		FileName        [1]uint16
	}
	nameOffset := unsafe.Offsetof(renameInformation{}.FileName)
	// Eight-byte elements keep the header aligned.
	buffer := make([]uint64, (max(nameOffset+uintptr(len(newName)*2), unsafe.Sizeof(renameInformation{}))+7)/8)
	information := (*renameInformation)(unsafe.Pointer(&buffer[0]))
	information.RootDirectory = windows.Handle(targetParent.Fd())
	information.FileNameLength = uint32(len(newName) * 2)
	copy(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buffer[0]), nameOffset)), len(newName)), newName)
	return ntError(windows.NtSetInformationFile(file, &status, (*byte)(unsafe.Pointer(&buffer[0])), uint32(len(buffer)*8), windows.FileRenameInformation))
}

// ntError turns an NTSTATUS into the error the same failure has elsewhere, so
// that errors.Is(err, os.ErrExist) and the like hold.
func ntError(err error) error {
	if status, ok := err.(windows.NTStatus); ok {
		return status.Errno()
	}
	return err
}

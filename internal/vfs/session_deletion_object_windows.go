package vfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// sessionDeletionObjectFromFile identifies a file on NTFS. Its file ID holds
// the record number and, in the top 16 bits, a sequence number that NTFS raises
// each time the record is used for another file. That is what an inode number
// and its generation are elsewhere.
func sessionDeletionObjectFromFile(file *os.File, _ os.FileInfo) (SessionDeletionPurgeObject, error) {
	if file == nil {
		return SessionDeletionPurgeObject{}, errors.New("session deletion object has no open Windows identity")
	}
	handle := windows.Handle(file.Fd())
	var filesystem [32]uint16
	if err := windows.GetVolumeInformationByHandle(handle, nil, 0, nil, nil, nil, &filesystem[0], uint32(len(filesystem))); err != nil {
		return SessionDeletionPurgeObject{}, fmt.Errorf("read the filesystem of a session deletion object: %w", err)
	}
	if name := windows.UTF16ToString(filesystem[:]); name != "NTFS" {
		return SessionDeletionPurgeObject{}, fmt.Errorf("stable session deletion object identity needs NTFS, not %s", name)
	}
	var information windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &information); err != nil {
		return SessionDeletionPurgeObject{}, fmt.Errorf("read Windows session deletion identity: %w", err)
	}
	const recordBits = 48
	id := uint64(information.FileIndexHigh)<<32 | uint64(information.FileIndexLow)
	return SessionDeletionPurgeObject{
		IdentityProof:     sessionDeletionObjectProofWindows,
		GenerationSource:  sessionDeletionGenerationSourceWindows,
		BirthtimeSource:   sessionDeletionBirthtimeSourceWindows,
		Device:            uint64(information.VolumeSerialNumber),
		Inode:             id & (1<<recordBits - 1),
		Generation:        id >> recordBits,
		BirthtimeUnixNano: information.CreationTime.Nanoseconds(),
	}, nil
}

// captureSessionDeletionXattrs refuses a file that carries anything besides its
// contents. On Windows that is a named stream, such as the mark of a download,
// or an extended attribute, as WSL uses for the owner of a file.
func captureSessionDeletionXattrs(file *os.File, _ os.FileInfo, path string) (SessionDeletionPurgeXattrs, error) {
	streams, err := namedStreams(windows.Handle(file.Fd()))
	if err != nil {
		return SessionDeletionPurgeXattrs{}, fmt.Errorf("read the streams of a session deletion object: %w", err)
	}
	if len(streams) != 0 {
		return SessionDeletionPurgeXattrs{}, fmt.Errorf("unproved named streams prevent exact session deletion purge: %s", path)
	}
	attributes, err := extendedAttributeBytes(windows.Handle(file.Fd()))
	if err != nil {
		return SessionDeletionPurgeXattrs{}, fmt.Errorf("read the extended attributes of a session deletion object: %w", err)
	}
	if attributes != 0 {
		return SessionDeletionPurgeXattrs{}, fmt.Errorf("unproved extended attributes prevent exact session deletion purge: %s", path)
	}
	empty := sha256.Sum256(nil)
	return SessionDeletionPurgeXattrs{SHA256: hex.EncodeToString(empty[:])}, nil
}

var ntQueryInformationFile = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtQueryInformationFile")

// extendedAttributeBytes returns how much room the extended attributes take.
func extendedAttributeBytes(handle windows.Handle) (uint32, error) {
	const fileEaInformation = 7
	var status windows.IO_STATUS_BLOCK
	var size uint32 // FILE_EA_INFORMATION
	result, _, _ := ntQueryInformationFile.Call(uintptr(handle), uintptr(unsafe.Pointer(&status)),
		uintptr(unsafe.Pointer(&size)), unsafe.Sizeof(size), fileEaInformation)
	if status := windows.NTStatus(result); status != windows.STATUS_SUCCESS {
		return 0, status
	}
	return size, nil
}

func namedStreams(handle windows.Handle) ([]string, error) {
	// FILE_STREAM_INFO
	type streamInformation struct {
		NextEntryOffset      uint32
		StreamNameLength     uint32
		StreamSize           int64
		StreamAllocationSize int64
		StreamName           [1]uint16
	}
	buffer := make([]uint64, 64<<10/8)
	size := uintptr(len(buffer) * 8)
	err := windows.GetFileInformationByHandleEx(handle, windows.FileStreamInfo, (*byte)(unsafe.Pointer(&buffer[0])), uint32(size))
	if errors.Is(err, windows.ERROR_HANDLE_EOF) {
		// A directory without streams.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for offset := uintptr(0); ; {
		entry := (*streamInformation)(unsafe.Add(unsafe.Pointer(&buffer[0]), offset))
		start := offset + unsafe.Offsetof(entry.StreamName)
		if start+uintptr(entry.StreamNameLength) > size {
			return nil, errors.New("Windows returned a truncated stream list")
		}
		name := windows.UTF16ToString(unsafe.Slice((*uint16)(unsafe.Add(unsafe.Pointer(&buffer[0]), start)), entry.StreamNameLength/2))
		if !strings.EqualFold(name, "::$DATA") {
			names = append(names, name)
		}
		if entry.NextEntryOffset == 0 {
			return names, nil
		}
		offset += uintptr(entry.NextEntryOffset)
	}
}

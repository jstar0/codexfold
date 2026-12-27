package storage

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Lstat is os.Lstat with what FileMetadataUnchanged and MetadataSettled need.
// Go leaves out the change time and the file ID on Windows.
//
// NTFS moves the change time with every write, truncate, rename and attribute
// change, also while the writer still has the file open. A program can set it,
// but only through a call made for that; setting the ordinary times moves it.
func Lstat(path string) (os.FileInfo, error) {
	return stat(path, windows.FILE_FLAG_OPEN_REPARSE_POINT)
}

func statFollowing(path string) (os.FileInfo, error) { return stat(path, 0) }

// changeStat has the names of the fields that Unix systems use.
type changeStat struct {
	Dev, Ino uint64
	Ctim     struct{ Sec, Nsec int64 }
}

type changeInfo struct {
	os.FileInfo
	stat changeStat
}

func (i *changeInfo) Sys() any { return &i.stat }

func stat(path string, flags uint32) (os.FileInfo, error) {
	fail := func(err error) (os.FileInfo, error) { return nil, &os.PathError{Op: "lstat", Path: path, Err: err} }
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return fail(err)
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|flags, 0)
	if err != nil {
		return fail(err)
	}
	// One handle answers everything, so it is all about the same file.
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	var basic struct {
		creation, access, write, change int64
		attributes                      uint32
		_                               uint32
	}
	var identity windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandleEx(handle, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return fail(err)
	}
	if err := windows.GetFileInformationByHandle(handle, &identity); err != nil {
		return fail(err)
	}
	if basic.change == 0 {
		return info, nil // This filesystem has none, so nothing is reused.
	}
	result := &changeInfo{FileInfo: info}
	result.stat.Dev = uint64(identity.VolumeSerialNumber)
	result.stat.Ino = uint64(identity.FileIndexHigh)<<32 | uint64(identity.FileIndexLow)
	changed := windows.Filetime{LowDateTime: uint32(basic.change), HighDateTime: uint32(basic.change >> 32)}
	nanoseconds := changed.Nanoseconds()
	result.stat.Ctim.Sec, result.stat.Ctim.Nsec = nanoseconds/1e9, nanoseconds%1e9
	return result, nil
}

func sameFile(a, b os.FileInfo) bool {
	x, xok := a.(*changeInfo)
	y, yok := b.(*changeInfo)
	if !xok || !yok {
		return os.SameFile(a, b)
	}
	return x.stat.Dev == y.stat.Dev && x.stat.Ino == y.stat.Ino
}

package mountid

import (
	"errors"
	"fmt"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenFiles tells other processes which programs have a file open in the mount.
// Windows does not say that, and a service that hangs cannot be asked. So the
// numbers of the programs are in memory that both can see.
type OpenFiles struct {
	programs *openPrograms
}

// openPrograms has room for more open files than anybody has. Those that do not
// fit are left out.
type openPrograms [1024]atomic.Uint32

// ShareOpenFiles begins an empty list for the mount at mountPoint, which lasts as
// long as this process.
func ShareOpenFiles(mountPoint string) (*OpenFiles, error) {
	name, err := objectName(`Local\codexfold-open-`, mountPoint)
	if err != nil {
		return nil, err
	}
	security, err := ownerOnly()
	if err != nil {
		return nil, err
	}
	mapping, err := windows.CreateFileMapping(windows.InvalidHandle, security, windows.PAGE_READWRITE, 0, uint32(unsafe.Sizeof(openPrograms{})), name)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return nil, fmt.Errorf("share which files are open: %w", err)
	}
	// Both stay open until the process ends.
	programs, err := viewOpenPrograms(mapping, windows.FILE_MAP_WRITE)
	if err != nil {
		return nil, errors.Join(err, windows.CloseHandle(mapping))
	}
	// An earlier service that has not quite gone may have left some.
	for index := range programs {
		programs[index].Store(0)
	}
	return &OpenFiles{programs: programs}, nil
}

// Opened records that program pid has opened a file, until closed is called.
func (o *OpenFiles) Opened(pid uint32) (closed func()) {
	for index := range o.programs {
		if o.programs[index].CompareAndSwap(0, pid) {
			return func() { o.programs[index].Store(0) }
		}
	}
	return func() {}
}

// ReadOpenFiles returns the programs that have a file open in the mount at
// mountPoint, as its service wrote them down.
func ReadOpenFiles(mountPoint string) (pids []uint32, err error) {
	name, err := objectName(`Local\codexfold-open-`, mountPoint)
	if err != nil {
		return nil, err
	}
	mapping, _, callErr := openFileMapping.Call(windows.FILE_MAP_READ, 0, uintptr(unsafe.Pointer(name)))
	if mapping == 0 {
		return nil, fmt.Errorf("the service does not say which files are open: %w", callErr)
	}
	defer windows.CloseHandle(windows.Handle(mapping))
	programs, err := viewOpenPrograms(windows.Handle(mapping), windows.FILE_MAP_READ)
	if err != nil {
		return nil, err
	}
	defer windows.UnmapViewOfFile(uintptr(unsafe.Pointer(programs)))
	for index := range programs {
		if pid := programs[index].Load(); pid != 0 {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

var (
	openFileMapping = windows.NewLazySystemDLL("kernel32.dll").NewProc("OpenFileMappingW")
	waitNamedPipe   = windows.NewLazySystemDLL("kernel32.dll").NewProc("WaitNamedPipeW")
)

func viewOpenPrograms(mapping windows.Handle, access uint32) (*openPrograms, error) {
	address, err := windows.MapViewOfFile(mapping, access, 0, 0, unsafe.Sizeof(openPrograms{}))
	if err != nil {
		return nil, fmt.Errorf("read which files are open: %w", err)
	}
	return *(**openPrograms)(unsafe.Pointer(&address)), nil
}

// Listens reports whether there is a service for the mount at mountPoint, which
// may hang. It does not ask it anything.
func Listens(mountPoint string) (bool, error) {
	name, err := pipeName(mountPoint)
	if err != nil {
		return false, err
	}
	ok, _, callErr := waitNamedPipe.Call(uintptr(unsafe.Pointer(name)), 1)
	return ok != 0 || !errors.Is(callErr, windows.ERROR_FILE_NOT_FOUND), nil
}

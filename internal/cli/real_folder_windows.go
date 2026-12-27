package cli

import (
	"os"

	"golang.org/x/sys/windows"
)

// realFolder returns the path of an existing folder without links. Go does not
// follow junctions in filepath.EvalSymlinks.
func realFolder(path string) (string, error) {
	folder, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer folder.Close()
	for size := uint32(512); ; {
		name := make([]uint16, size)
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(folder.Fd()), &name[0], size, 0)
		if err != nil {
			return "", os.NewSyscallError("GetFinalPathNameByHandle", err)
		}
		if n < size {
			return windows.UTF16ToString(name[:n]), nil
		}
		size = n + 1
	}
}

package mountid

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// readFresh reads a small file as it is now. macOS 26 keeps what it once read
// of a file, and the mount cannot tell it that a new service answers now. So
// this asks the system to drop what it keeps of the file first. That works as
// long as the size stays the same, which holds for every mount identity.
func readFresh(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if size := info.Size(); info.Mode().IsRegular() && size > 0 && size <= 4096 {
		// A file that the system may not keep cannot be mapped everywhere, and
		// then there is nothing to drop.
		if mapped, err := unix.Mmap(int(file.Fd()), 0, int(size), unix.PROT_READ, unix.MAP_SHARED); err == nil {
			_ = unix.Msync(mapped, unix.MS_INVALIDATE)
			_ = unix.Munmap(mapped)
		}
	}
	return io.ReadAll(file)
}

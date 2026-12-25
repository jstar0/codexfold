//go:build (darwin && fuse && cgo) || (linux && fuse && fuse3 && cgo)

package mountfs

import (
	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sys/unix"
)

func setFileTimes(path string, times []fuse.Timespec) int {
	values := []unix.Timespec{{Sec: times[0].Sec, Nsec: times[0].Nsec}, {Sec: times[1].Sec, Nsec: times[1].Nsec}}
	return unixResult(unix.UtimesNanoAt(unix.AT_FDCWD, path, values, 0))
}

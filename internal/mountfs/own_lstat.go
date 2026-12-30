//go:build darwin || linux || windows

package mountfs

import (
	"os"
	"path"
	"syscall"
	"time"
)

// ownLstat answers the process that serves f, which must not go through its own
// mount; see mountid.Own.
func ownLstat(f *Filesystem, name string) (os.FileInfo, error) {
	attribute, errno := f.Getattr(name)
	if errno != 0 {
		return nil, &os.PathError{Op: "lstat", Path: name, Err: errno}
	}
	return ownInfo{name: path.Base(name), Attr: attribute}, nil
}

type ownInfo struct {
	name string
	Attr
}

func (i ownInfo) Name() string       { return i.name }
func (i ownInfo) Size() int64        { return i.Attr.Size }
func (i ownInfo) ModTime() time.Time { return i.Attr.ModTime }
func (i ownInfo) IsDir() bool        { return i.Mode().IsDir() }
func (i ownInfo) Sys() any           { return nil }
func (i ownInfo) Mode() os.FileMode {
	mode := os.FileMode(i.Attr.Mode & 0o777)
	switch i.Attr.Mode & syscall.S_IFMT {
	case syscall.S_IFREG:
		return mode
	case syscall.S_IFDIR:
		return mode | os.ModeDir
	default:
		return mode | os.ModeIrregular
	}
}

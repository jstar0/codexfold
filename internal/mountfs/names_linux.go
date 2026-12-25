package mountfs

import (
	"sync"

	"github.com/hanwen/go-fuse/v2/fuse"
)

// steadyNames keeps every name still while a request uses it. go-fuse gives a
// file its new name, or takes its name away, only after the kernelNode has done
// so in the store or on the disk. A request that came in between would open the
// file that has just got the name, or give the name back to the file that has
// just lost it, and then writes would reach the wrong one.
//
// Reading, writing and closing use a file and no name, and wait for nobody.
type steadyNames struct {
	fuse.RawFileSystem
	names sync.RWMutex
}

func (s *steadyNames) change(request func() fuse.Status) fuse.Status {
	s.names.Lock()
	defer s.names.Unlock()
	return request()
}

func (s *steadyNames) use(request func() fuse.Status) fuse.Status {
	s.names.RLock()
	defer s.names.RUnlock()
	return request()
}

func (s *steadyNames) Rename(cancel <-chan struct{}, in *fuse.RenameIn, name, newName string) fuse.Status {
	return s.change(func() fuse.Status { return s.RawFileSystem.Rename(cancel, in, name, newName) })
}

func (s *steadyNames) Unlink(cancel <-chan struct{}, in *fuse.InHeader, name string) fuse.Status {
	return s.change(func() fuse.Status { return s.RawFileSystem.Unlink(cancel, in, name) })
}

func (s *steadyNames) Rmdir(cancel <-chan struct{}, in *fuse.InHeader, name string) fuse.Status {
	return s.change(func() fuse.Status { return s.RawFileSystem.Rmdir(cancel, in, name) })
}

func (s *steadyNames) Lookup(cancel <-chan struct{}, in *fuse.InHeader, name string, out *fuse.EntryOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.Lookup(cancel, in, name, out) })
}

func (s *steadyNames) Create(cancel <-chan struct{}, in *fuse.CreateIn, name string, out *fuse.CreateOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.Create(cancel, in, name, out) })
}

func (s *steadyNames) Mkdir(cancel <-chan struct{}, in *fuse.MkdirIn, name string, out *fuse.EntryOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.Mkdir(cancel, in, name, out) })
}

func (s *steadyNames) Open(cancel <-chan struct{}, in *fuse.OpenIn, out *fuse.OpenOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.Open(cancel, in, out) })
}

func (s *steadyNames) GetAttr(cancel <-chan struct{}, in *fuse.GetAttrIn, out *fuse.AttrOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.GetAttr(cancel, in, out) })
}

func (s *steadyNames) SetAttr(cancel <-chan struct{}, in *fuse.SetAttrIn, out *fuse.AttrOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.SetAttr(cancel, in, out) })
}

func (s *steadyNames) OpenDir(cancel <-chan struct{}, in *fuse.OpenIn, out *fuse.OpenOut) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.OpenDir(cancel, in, out) })
}

func (s *steadyNames) ReadDir(cancel <-chan struct{}, in *fuse.ReadIn, out *fuse.DirEntryList) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.ReadDir(cancel, in, out) })
}

func (s *steadyNames) ReadDirPlus(cancel <-chan struct{}, in *fuse.ReadIn, out *fuse.DirEntryList) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.ReadDirPlus(cancel, in, out) })
}

func (s *steadyNames) FsyncDir(cancel <-chan struct{}, in *fuse.FsyncIn) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.FsyncDir(cancel, in) })
}

func (s *steadyNames) Readlink(cancel <-chan struct{}, in *fuse.InHeader) (target []byte, status fuse.Status) {
	status = s.use(func() (status fuse.Status) {
		target, status = s.RawFileSystem.Readlink(cancel, in)
		return status
	})
	return target, status
}

func (s *steadyNames) GetXAttr(cancel <-chan struct{}, in *fuse.InHeader, attribute string, value []byte) (size uint32, status fuse.Status) {
	status = s.use(func() (status fuse.Status) {
		size, status = s.RawFileSystem.GetXAttr(cancel, in, attribute, value)
		return status
	})
	return size, status
}

func (s *steadyNames) ListXAttr(cancel <-chan struct{}, in *fuse.InHeader, list []byte) (size uint32, status fuse.Status) {
	status = s.use(func() (status fuse.Status) {
		size, status = s.RawFileSystem.ListXAttr(cancel, in, list)
		return status
	})
	return size, status
}

func (s *steadyNames) SetXAttr(cancel <-chan struct{}, in *fuse.SetXAttrIn, attribute string, value []byte) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.SetXAttr(cancel, in, attribute, value) })
}

func (s *steadyNames) RemoveXAttr(cancel <-chan struct{}, in *fuse.InHeader, attribute string) fuse.Status {
	return s.use(func() fuse.Status { return s.RawFileSystem.RemoveXAttr(cancel, in, attribute) })
}

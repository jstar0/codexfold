//go:build linux && fuse && fuse3 && cgo

package mountfs

// cgofuse only looks for libfuse3.so.3. Debian 13, Ubuntu 26.04 and other
// systems with libfuse 3.17 or later have libfuse3.so.4 instead, which keeps
// the interface of 3.10. libfuse_linux.c tries it when the first is missing.
// Remove both files once cgofuse does this itself:
// https://github.com/winfsp/cgofuse/pull/112

// #cgo LDFLAGS: -Wl,--wrap=dlopen -ldl
import "C"

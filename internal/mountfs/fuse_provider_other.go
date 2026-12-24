//go:build linux && fuse && fuse3 && cgo

package mountfs

func validateFuseProvider() error { return nil }

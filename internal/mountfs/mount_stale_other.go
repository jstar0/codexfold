//go:build !linux && !windows

package mountfs

func recoverStaleMount(string) error { return nil }

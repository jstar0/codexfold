//go:build !linux && !windows

package desktop

func newHost() (host, int) { return nil, windowNoWebKit }

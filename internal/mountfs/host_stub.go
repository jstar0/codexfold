//go:build (!darwin && !linux && !windows) || (darwin && (!fuse || !cgo)) || (windows && cgo)

package mountfs

import "context"

func Available() bool { return false }

func mountHost(context.Context, HostOptions) error { return ErrPrerequisite }

package mountfs

import "context"

// The Windows mount, still to be written. host_cgofuse.go is the finished one
// for Linux: every operation goes to HostOptions.Filesystem, which decides.

// Available reports whether this build can mount.
func Available() bool { return false }

// mountHost serves options.Filesystem at options.MountPoint until ctx ends or
// the mount is removed. Mount has already checked the options.
func mountHost(context.Context, HostOptions) error { return ErrPrerequisite }

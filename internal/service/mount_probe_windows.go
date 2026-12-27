package service

// ProbeMount asks this whether path is a CodexFold mount that answers. The
// Linux version reads the mount's identity file, mountid.Path.
func defaultMountProbe(string) error { return ErrNotBuilt }

// MountPresent reports whether anything is mounted at path.
func MountPresent(string) (bool, error) { return false, nil }

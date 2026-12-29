package mountfs

// SetNameRefresher installs what makes the kernel look again at files that
// appeared or changed behind the mount. It gets their routes.
//
// It asks through the mount, so it has to do that in another process. A service
// that is killed with a file open in its own mount cannot end before the mount
// answers, and the mount may be waiting for the service to end.
func (f *Filesystem) SetNameRefresher(refresh func(routes []string) error) {
	f.mu.Lock()
	f.refreshNames = refresh
	f.mu.Unlock()
}

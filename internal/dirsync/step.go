package dirsync

// step is set only by tests. See Watch.
var step func()

// Step marks a moment at which a crash would leave files half changed. Sync
// marks one as well.
func Step() {
	if step != nil {
		step()
	}
}

// Watch calls do at every such moment until stop is called. Tests use it to see
// what a crash would leave. It is not for use while anything else runs.
func Watch(do func()) (stop func()) {
	step = do
	return func() { step = nil }
}

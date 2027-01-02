//go:build !linux && !windows

package service

// CanEndHanging says whether a service that hangs is ended here. On macOS its
// supervisor does that.
const CanEndHanging = false

// ProcessProgress is not known here.
func ProcessProgress(int) string { return "" }

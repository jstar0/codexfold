//go:build !darwin

package mountfs

import "errors"

// LookAgain is only needed on macOS.
func LookAgain([]string) error { return errors.ErrUnsupported }

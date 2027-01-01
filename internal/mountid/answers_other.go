//go:build !windows && !darwin

package mountid

import "time"

func listen(Own) (end func(), err error) { return func() {}, nil }

// Answers reports whether the service of the mount at mountPoint still answers.
// Only Windows and macOS need to ask before they read.
func Answers(string, time.Duration) error { return nil }

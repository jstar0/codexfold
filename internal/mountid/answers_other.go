//go:build !windows

package mountid

import "time"

func listen(Own) (end func(), err error) { return func() {}, nil }

// Answers reports whether the service of the mount at mountPoint still answers.
// Only Windows needs to ask before it reads.
func Answers(string, time.Duration) error { return nil }

//go:build !windows && !darwin && !linux

package mountid

import "time"

func listen(Own) (end func(), err error) { return func() {}, nil }

// Answers reports whether the service of the mount at mountPoint still answers.
// Nothing can be mounted here.
func Answers(string, time.Duration) error { return nil }

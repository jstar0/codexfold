//go:build !darwin

package cli

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestAServiceWhoseMountNeverComesUpEnds(t *testing.T) {
	previous := endHangingMount
	t.Cleanup(func() { endHangingMount = previous })
	for name, test := range map[string]struct {
		limit, mounted, ended time.Duration
	}{
		"never":                 {0, 0, 3 * time.Minute},
		"never, with a limit":   {18 * time.Second, 0, 18 * time.Second},
		"just in time":          {0, 3*time.Minute - time.Second, 0},
		"at once, and it stays": {0, time.Second, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				begun, ended := time.Now(), make(chan time.Duration, 1)
				endHangingMount = func() { ended <- time.Since(begun) }
				var said strings.Builder
				ready := endUnlessMounted(&said, test.limit)
				if test.mounted != 0 {
					time.Sleep(test.mounted)
					ready()
				}
				time.Sleep(time.Hour)
				synctest.Wait()
				after := time.Duration(0)
				select {
				case after = <-ended:
				default:
				}
				if after != test.ended || (said.Len() != 0) != (test.ended != 0) {
					t.Errorf("ended after %s, said %q", after, said.String())
				}
			})
		})
	}
}

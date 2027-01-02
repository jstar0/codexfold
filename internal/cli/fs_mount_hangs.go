package cli

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/jstar0/codexfold/internal/service"
)

// endHangingMount ends this process. Like a crash, it loses nothing.
var endHangingMount = func() { os.Exit(1) }

// endUnlessMounted ends the service if ready is not called within the limit, so
// that the system starts the next one. From outside, a service that waits for its
// mount for ever looks like one that works, because its other work goes on. On
// macOS the supervisor takes care of this.
func endUnlessMounted(event io.Writer, limit time.Duration) (ready func()) {
	if runtime.GOOS == "darwin" {
		return func() {}
	}
	if limit <= 0 {
		limit = service.DefaultSilenceLimit
	}
	timer := time.AfterFunc(limit, func() {
		_, _ = fmt.Fprintf(event, "mounting hangs: nothing happened for %s, so the service ends\n", limit)
		endHangingMount()
	})
	return func() { timer.Stop() }
}

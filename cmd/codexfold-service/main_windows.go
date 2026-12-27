// codexfold-service is started by the Windows Task Scheduler and keeps the
// filesystem running. It is a program of its own because it must not have a
// console: codexfold itself would show a window at every logon. Build it with
// -ldflags=-H=windowsgui.
package main

import (
	"os"

	"github.com/jstar0/codexfold/internal/service"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	// Whatever went wrong is in the log of the service.
	if err := service.RunWindowsSupervisor(os.Args[1]); err != nil {
		os.Exit(1)
	}
}

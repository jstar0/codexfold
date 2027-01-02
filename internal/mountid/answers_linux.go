package mountid

import (
	"context"
	"os/exec"
)

// AskService is like Ask, and answered gets whether a service gave the answer. A
// mount that the last service left behind answers as well, with an error for
// everything.
func AskService(mountPoint string) (answered <-chan bool, giveUp func(), err error) {
	first, giveUpFirst, err := Ask(mountPoint)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() {
		defer cancel()
		<-first
		// Only a service knows how large its file system is.
		done <- exec.CommandContext(ctx, "stat", "-f", mountPoint).Run() == nil
	}()
	return done, func() { cancel(); giveUpFirst() }, nil
}

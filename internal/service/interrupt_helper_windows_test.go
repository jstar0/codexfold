package service

import (
	"fmt"
	"os"
	"os/signal"
	"testing"
	"time"
)

const interruptHelper = "CODEXFOLD_TEST_INTERRUPT_HELPER"

// TestInterruptHelper is the service of TestSupervisorStopsItsServiceCleanly.
func TestInterruptHelper(t *testing.T) {
	if os.Getenv(interruptHelper) == "" {
		t.Skip("only runs as a child process")
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	fmt.Println("ready")
	select {
	case <-interrupted:
		fmt.Println("ended cleanly")
	case <-time.After(20 * time.Second):
		t.Fatal("nobody asked")
	}
}

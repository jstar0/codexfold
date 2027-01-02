//go:build linux || windows

package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/jstar0/codexfold/internal/service"
)

// TestHelperServiceThatDoesNotMount is another process that is the service.
func TestHelperServiceThatDoesNotMount(t *testing.T) {
	path := os.Getenv("CODEXFOLD_TEST_SERVICE_LOCK")
	if path == "" {
		t.Skip("only a helper")
	}
	if _, err := service.AcquireProcessLock(path); err != nil {
		t.Fatal(err)
	}
	fmt.Println("locked")
	for {
		time.Sleep(10 * time.Millisecond)
	}
}

// Files have to be written back as well when the service hangs. It holds its
// lock then, and neither it nor its mount ever answers.
func TestAServiceThatHangsIsEnded(t *testing.T) {
	nothing := errors.New("nothing is mounted")
	for name, test := range map[string]struct {
		mount         error
		suspend, ends bool
	}{
		"it works without a mount":     {mount: nothing},
		"its mount does not answer":    {mount: fmt.Errorf("probe: %w", mountid.ErrSilent), ends: true},
		"it was suspended":             {mount: nothing, suspend: true, ends: true},
		"suspended, and mount as well": {mount: mountid.ErrSilent, suspend: true, ends: true},
	} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			owner := &mountlessService{home: home, store: filepath.Join(home, "fold-store"), mount: filepath.Join(home, "fold-fs"), nativeRoot: filepath.Join(home, "fold-native")}
			command := exec.Command(os.Args[0], "-test.run=^TestHelperServiceThatDoesNotMount$")
			command.Env = append(os.Environ(), "CODEXFOLD_TEST_SERVICE_LOCK="+filepath.Join(owner.store, "fs", "service.lock"))
			output, err := command.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			t.Cleanup(func() { _ = command.Process.Kill(); <-ended })
			if _, err := io.ReadFull(output, make([]byte, len("locked"))); err != nil {
				t.Fatal(err)
			}
			go func() {
				_ = command.Wait()
				close(ended)
			}()
			if test.suspend {
				suspendProcess(t, command.Process.Pid)
			}
			setMountHealth(t, test.mount)
			oldPatience := mountPatience
			t.Cleanup(func() { mountPatience = oldPatience })
			mountPatience = 2 * time.Second

			withoutMount, err := owner.takeOver(t.Context())
			if err != nil || !withoutMount || (owner.ended != nil) != test.ends {
				t.Fatalf("without mount %t, took over %t, %v", withoutMount, owner.ended != nil, err)
			}
			select {
			case <-ended:
				if !test.ends {
					t.Fatal("a service that works was ended")
				}
			default:
				if test.ends {
					t.Fatal("it still runs")
				}
			}
			if err := owner.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

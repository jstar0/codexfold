//go:build linux || windows

package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestHelperServiceThatWaitsInItsStart holds the lock and waits for ever for
// something, while its runtime goes on and it looks again and again. With
// CODEXFOLD_TEST_READS it reads a little instead, as from a slow disk.
func TestHelperServiceThatWaitsInItsStart(t *testing.T) {
	folder := os.Getenv("CODEXFOLD_TEST_WAITS")
	if folder == "" {
		t.Skip("only a helper")
	}
	lock, err := AcquireProcessLock(filepath.Join(folder, "service.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	reads := os.Getenv("CODEXFOLD_TEST_READS") != ""
	if err := os.WriteFile(filepath.Join(folder, "ready"), make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	for {
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
		if reads {
			_, _ = os.ReadFile(filepath.Join(folder, "ready"))
		}
	}
}

func TestAServiceThatWaitsInItsStartIsEnded(t *testing.T) {
	for name, reads := range map[string]string{"it waits": "", "it reads": "yes"} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			command := exec.Command(os.Args[0], "-test.run=^TestHelperServiceThatWaitsInItsStart$")
			command.Env = append(os.Environ(), "CODEXFOLD_TEST_WAITS="+folder, "CODEXFOLD_TEST_READS="+reads)
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			ended := make(chan struct{})
			go func() {
				_ = command.Wait()
				close(ended)
			}()
			t.Cleanup(func() {
				_ = command.Process.Kill()
				<-ended
			})
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(folder, "ready")); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the helper did not start")
				}
			}
			pid := command.Process.Pid
			before := ProcessProgress(pid)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			var said []string
			watch := &HangingWatch{
				Limit:       1800 * time.Millisecond,
				Mounted:     func() (bool, error) { return false, nil },
				Transferred: func() (uint64, bool) { return ProcessTransferred(pid) },
				Processor:   func() time.Duration { return 0 }, // The many collections are only here.
				End: func() error {
					if ProcessProgress(pid) == before {
						t.Error("the helper does not run at all")
					}
					cancel()
					return EndHanging(filepath.Join(folder, "service.lock"), pid)
				},
				RecordPath: filepath.Join(folder, "service-hangs.json"),
				Event:      func(text string) { said = append(said, text) },
			}
			watch.Run(ctx)
			if reads != "" {
				select {
				case <-ended:
					t.Errorf("a service that reads was ended, said %q", said)
				default:
				}
				return
			}
			select {
			case <-ended:
			case <-time.After(5 * time.Second):
				t.Errorf("it still runs, said %q", said)
			}
			if len(said) != 1 || !strings.Contains(said[0], "is ended") {
				t.Errorf("said %q", said)
			}
		})
	}
}

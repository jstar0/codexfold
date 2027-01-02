package mountid

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAnswersTellsAServiceThatHangsFromOneThatWorks(t *testing.T) {
	mountPoint := filepath.Join(t.TempDir(), "mount")
	if err := Answers(mountPoint, time.Second); err == nil {
		t.Fatal("nobody serves it")
	}
	identity, err := New(strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	value := func() ([]byte, error) { return []byte(identity), nil }
	for range 3 { // The name is free again at once.
		end, err := listen(Own{MountPoint: mountPoint, Identity: value})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := listen(Own{MountPoint: mountPoint, Identity: value}); err == nil {
			t.Fatal("two services answer for one mount")
		}
		var group sync.WaitGroup
		for range 30 {
			group.Go(func() {
				if err := Answers(strings.ToUpper(mountPoint), 5*time.Second); err != nil {
					t.Error(err)
				}
			})
		}
		group.Wait()
		end()
	}

	hangs := make(chan struct{})
	end, err := listen(Own{MountPoint: mountPoint, Identity: func() ([]byte, error) { <-hangs; return nil, errors.New("late") }})
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	if err := Answers(mountPoint, 200*time.Millisecond); !errors.Is(err, ErrSilent) || time.Since(started) > 2*time.Second {
		t.Fatalf("%v after %s", err, time.Since(started))
	}
	close(hangs)
	end()
}

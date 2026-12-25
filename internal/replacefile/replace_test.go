package replacefile

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Both have to work: the writer is Codex, and a reader has to see one whole
// version or the other.
func TestReplaceWhileOthersRead(t *testing.T) {
	directory := t.TempDir()
	target := filepath.Join(directory, "state.json")
	first, second := strings.Repeat("a", 4096), strings.Repeat("b", 4096)
	if err := os.WriteFile(target, []byte(first), 0o600); err != nil {
		t.Fatal(err)
	}
	var stop atomic.Bool
	var reads, failedReads, torn atomic.Int64
	var lastRead atomic.Value
	var readers sync.WaitGroup
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for !stop.Load() {
				reads.Add(1)
				data, err := Read(target)
				if err != nil {
					failedReads.Add(1)
					lastRead.Store(err.Error())
				} else if string(data) != first && string(data) != second {
					torn.Add(1)
				}
			}
		}()
	}
	failed, count := 0, 0
	var last error
	for start := time.Now(); time.Since(start) < 2*time.Second; count++ {
		source := filepath.Join(directory, "next")
		content := first
		if count%2 == 0 {
			content = second
		}
		if err := os.WriteFile(source, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := Replace(source, target); err != nil {
			failed, last = failed+1, err
		}
	}
	stop.Store(true)
	readers.Wait()
	if failed != 0 || failedReads.Load() != 0 || torn.Load() != 0 {
		t.Fatalf("replaced %d times, %d failed (%v); read %d times, %d failed (%v), %d mixed", count, failed, last, reads.Load(), failedReads.Load(), lastRead.Load(), torn.Load())
	}
}

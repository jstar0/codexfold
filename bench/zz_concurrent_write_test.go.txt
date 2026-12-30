package vfs

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDiscoverSessionStatesBetweenBackingWrites(t *testing.T) {
	root := t.TempDir()
	manifest, reader, src := sessionFixture(t, root)
	s := openFixtureSession(t, root, manifest, reader, nil)
	w, err := s.OpenWriter()
	if err != nil {
		t.Fatal(err)
	}
	old := s.State()
	benchMismatch = make(chan struct{}, 1)
	t.Cleanup(func() { benchAfterCatalog = nil; benchMismatch = nil })
	type result struct {
		state SessionState
		err   error
	}
	seen := make(chan result, 1)
	var next SessionState
	benchAfterCatalog = func(path string, published SessionState) {
		if published.BackingPath == "" {
			return
		}
		next = published
		candidate := old
		candidate.Generation++
		candidate.BackingPath = published.BackingPath
		if candidate != published || old.BackingPath != "" {
			t.Fatal("unexpected state change")
		}
		go func() {
			current, err := InspectSessionState(path)
			seen <- result{current, err}
		}()
		select {
		case <-benchMismatch:
			t.Log("reader saw the old primary and published copy-on-write checkpoint before the writer was released")
		case <-time.After(10 * time.Second):
			t.Fatal("no crossover")
		}
	}
	if n, err := w.WriteAt(t.Context(), []byte("X"), 0); n != 1 || err != nil {
		t.Fatalf("n=%d err=%v", n, err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if next.BackingPath == "" {
		t.Fatal("missing publication")
	}
	got := <-seen
	t.Logf("concurrent read err=%v; new state=%v", got.err, got.state == next)
	if os.Getenv("EXPECT_RECHECK") == "true" {
		if got.err != nil || got.state != next {
			t.Fatal("recheck did not use the published state")
		}
	} else if got.err == nil || !strings.Contains(got.err.Error(), "primary session state differs from its published checkpoint") {
		t.Fatal("the narrow retry did not report the expected cause")
	}
	if current, err := InspectSessionState(s.statePath); err != nil || current != next {
		t.Fatalf("final state: %v", err)
	}
	r, err := s.OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	src[0] = 'X'
	if !bytes.Equal(readHandle(t, r), src) {
		t.Fatal("different bytes")
	}
	t.Log("primary and catalog agree after commit, including exact edited bytes")
}

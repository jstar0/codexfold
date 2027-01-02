//go:build !windows

package nfsmount

import (
	"path/filepath"
	"testing"
	"time"
)

func reviewNames(t *testing.T) *names {
	n, err := openNames(filepath.Join(t.TempDir(), "names"), func(message string) { t.Error(message) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(n.close)
	return n
}

// Request 1 takes long, and 300 others are done meanwhile.
func TestReviewARepeatedRequestThatWaits(t *testing.T) {
	n := reviewNames(t)
	n.begin(1)
	got := make(chan string, 1)
	go func() {
		reply, _ := n.begin(1)
		got <- string(reply)
	}()
	time.Sleep(200 * time.Millisecond)
	for id := range uint32(300) {
		n.begin(1000 + id)
		n.end(1000+id, []byte("other"))
	}
	n.end(1, []byte("reply"))
	select {
	case reply := <-got:
		t.Logf("the repeated request got %q", reply)
	case <-time.After(3 * time.Second):
		t.Error("the repeated request waits for ever")
	}
}

func TestReviewARepeatedRequestAfterManyOthers(t *testing.T) {
	n := reviewNames(t)
	n.begin(1)
	for id := range uint32(300) {
		n.begin(1000 + id)
		n.end(1000+id, []byte("other"))
	}
	got := make(chan bool, 1)
	go func() {
		reply, again := n.begin(1)
		got <- reply == nil && !again
	}()
	select {
	case twice := <-got:
		if twice {
			t.Error("the repeated request is worked on a second time while the first one is")
		}
	case <-time.After(time.Second):
	}
}

// The number comes again with another request, as it can after the Mac restarts.
func TestReviewTheSameNumberForSomethingElse(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	first, _ := m.create(sessions, "first", createNew, 0)
	m.write(first, 0, []byte("first"), 2)
	id := m.id - 1 // the creation
	m.stop()
	m.run(t)
	sessions = m.sessions()
	m.id, m.repeat = id, true
	second, status := m.create(sessions, "second", createNew, 0)
	if status != 0 {
		t.Fatal(status)
	}
	_, _, there := m.lookup(sessions, "second")
	m.write(second, 0, []byte("SECOND"), 2)
	data, _ := m.read(first, 0, 100)
	if there != 0 || string(data) != "first" {
		t.Errorf("second was created, but looking it up gives %d, and first has %q now", there, data)
	}
	m.stop()
}

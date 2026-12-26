package setup

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOlderVersion(t *testing.T) {
	for _, one := range []struct {
		version string
		want    bool
	}{{"2.0.23075", true}, {"1.12.22339", true}, {"2.1.25156", false}, {"2.2.26323", false}, {"10.0", false}, {"2", true}, {"", true}} {
		if got := older(one.version, oldestWinFsp); got != one.want {
			t.Errorf("older(%q) = %t", one.version, got)
		}
	}
}

// Whatever went wrong before, a session that is still there is never deleted.
func TestRemoveStoreKeepsAStoreThatIsStillNeeded(t *testing.T) {
	home := t.TempDir()
	store, native := filepath.Join(home, "fold-store"), filepath.Join(home, "fold-native")
	session := filepath.Join(native, "sessions", "2026", "one.jsonl")
	for _, folder := range []string{store, filepath.Dir(session)} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(session, []byte("content"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := Setup{home: home}
	if err := s.removeStore(); err == nil {
		t.Fatal("a session that was left there went unnoticed")
	}
	if !exists(session) || !exists(store) {
		t.Fatal("a session or its store was deleted")
	}
	if err := os.Remove(session); err != nil {
		t.Fatal(err)
	}
	if err := s.removeStore(); err != nil {
		t.Fatal(err)
	}
	if exists(store) || exists(native) {
		t.Fatal("the empty folders are still there")
	}
}

type patient struct{ waited chan struct{} }

func (patient) Busy(string)   {}
func (patient) Ask(Page) bool { return false }
func (p patient) Wait(_ Page, done func() bool) bool {
	close(p.waited)
	for !done() {
		time.Sleep(time.Millisecond)
	}
	return true
}

// The uninstaller may still be deleting when somebody installs again.
func TestOnlyOneSetupWorksAtATime(t *testing.T) {
	first := Setup{UI: patient{make(chan struct{})}}
	release, err := first.alone()
	if err != nil {
		t.Fatal(err)
	}
	second := Setup{UI: patient{make(chan struct{})}}
	done := make(chan error, 1)
	go func() {
		release, err := second.alone()
		if err == nil {
			release()
		}
		done <- err
	}()
	<-second.UI.(patient).waited
	select {
	case <-done:
		t.Fatal("two of them worked at the same time")
	case <-time.After(50 * time.Millisecond):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

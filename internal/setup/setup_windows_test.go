package setup

import (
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

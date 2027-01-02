package mountid

import "testing"

func TestAnOrdinaryFolderIsServed(t *testing.T) {
	answered, _, err := AskService(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !<-answered {
		t.Error("a folder that can be used does not count as served")
	}
}

package mountid

import (
	"testing"
	"time"
)

func TestAFolderAnswersWithoutTheFileThatIsAskedFor(t *testing.T) {
	for _, path := range []string{t.TempDir(), "/missing"} {
		if err := Answers(path, time.Minute); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if err := Answers(t.TempDir(), 0); err == nil {
		t.Error("no time to answer, and no error")
	}
}

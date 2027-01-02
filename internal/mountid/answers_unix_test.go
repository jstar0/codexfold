//go:build darwin || linux

package mountid

import (
	"errors"
	"testing"
	"time"
)

func TestAFolderAnswersWithoutTheFileThatIsAskedFor(t *testing.T) {
	for _, path := range []string{t.TempDir(), "/missing"} {
		if err := Answers(path, time.Minute); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if err := Answers(t.TempDir(), 0); !errors.Is(err, ErrSilent) {
		t.Errorf("no time to answer: %v", err)
	}
}

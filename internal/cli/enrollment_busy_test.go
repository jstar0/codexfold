package cli

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jstar0/codexfold/internal/storage"
)

func TestOnlyAHeldLockPostponesACycle(t *testing.T) {
	held := fmt.Errorf("%w: %q", storage.ErrOperationLockHeld, "objects")
	child := errors.New("pack build --store store: exit status 1: error: " + held.Error())
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"no error", nil, false},
		{"held lock", held, true},
		{"held lock in a child process", fmt.Errorf("resume pending enrollment pack: %w", child), true},
		{"two held locks", errors.Join(held, child), true},
		{"another error", errors.New("pack doctor reported 1 issue"), false},
		{"another error next to a held lock", errors.Join(held, errors.New("pack doctor reported 1 issue")), false},
	} {
		if got := storeWasBusy(test.err); got != test.want {
			t.Errorf("%s: busy=%t, want %t", test.name, got, test.want)
		}
	}
}

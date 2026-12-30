package cli

import (
	"errors"
	"github.com/jstar0/codexfold/internal/storage"
	"github.com/jstar0/codexfold/internal/vfs"
	"os"
	"strings"
	"testing"
)

func TestEnrollmentDaemonCommitsBeforeOldStateIsPurged(t *testing.T) {
	for _, mode := range []string{"delta", "backing"} {
		t.Run(mode, func(t *testing.T) {
			f := newFoldedFile(t, 2<<20)
			if mode == "delta" {
				f.write(madeUpRecords(2, 1<<20), len(f.content))
			} else {
				f.write([]byte("Different"), 0)
			}
			old := f.state()
			if (old.BackingPath != "") != (mode == "backing") {
				t.Fatal("wrong state")
			}
			current, answer := f.foldAgain()
			if !answer.Committed || current == old.SessionID {
				t.Fatalf("second fold: %+v", answer)
			}
			f.check()
			stale, err := storage.BenchPastMetadata(t.Context(), f.store, old.SessionID)
			if err != nil {
				t.Fatal(err)
			}
			f.removeOld(old)
			f.check()
			if _, err := vfs.LoadSessionDeletionPurge(f.store, old.SessionID); err != nil {
				t.Fatal(err)
			}
			err = stale()
			want := "stat active delta"
			if mode == "backing" {
				want = "stat writable backing"
			}
			if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), want+" for "+old.SessionID) {
				t.Fatalf("unexpected stale result: %v", err)
			}
			t.Logf("verified previous session deletion and exact new bytes; scan of previous session refused: %v", err)
			if _, err := storage.Scan(t.Context(), storage.Options{StoreDir: f.store}); err != nil {
				t.Fatal(err)
			}
			if f.id() != current {
				t.Fatal("new route changed")
			}
			f.finish()
			f.check()
			t.Log("fresh scan and pack passed, all edited bytes intact")
		})
	}
}

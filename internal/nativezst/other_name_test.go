package nativezst

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file with a second name, such as a hard link in a backup, keeps its bytes: it
// would be emptied under both names, and nothing serves it under the other one.
func TestAFileWithAnotherNameIsNeverEmptied(t *testing.T) {
	requireSupport(t)
	for _, linked := range []string{"before it is prepared", "before it is converted"} {
		t.Run(linked, func(t *testing.T) {
			store, native := fixture(t)
			path := filepath.Join(native, "sessions", "rollout-2026-09-01T10-00-00-0199aaaa-0000-7000-8000-000000000001.jsonl.zst")
			original := writeCodexZst(t, path, rolloutContent(1, 300), time.Date(2026, 9, 1, 10, 0, 0, 0, time.UTC))
			other := filepath.Join(filepath.Dir(store), "backup.zst")
			link := func() {
				if err := os.Link(path, other); err != nil {
					t.Fatal(err)
				}
			}
			source := NewSource(store, testPacks{})
			defer source.Close()
			if linked == "before it is prepared" {
				link()
			}
			prepared, err := Prepare(context.Background(), source, path)
			if linked == "before it is converted" && err == nil {
				link()
				err = Convert(store, prepared)
			} else if err == nil {
				t.Error("prepared")
				err = Convert(store, prepared)
			}
			if err == nil || errors.Is(err, ErrMarkerKept) {
				t.Errorf("converted: %v", err)
			}
			for _, name := range []string{path, other} {
				if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, original) {
					t.Errorf("%s holds other bytes now, %v", filepath.Base(name), err)
				}
			}
			// Once the other name is gone it is a file like any other.
			if err := os.Remove(other); err != nil {
				t.Fatal(err)
			}
			if prepared, err = Prepare(context.Background(), source, path); err != nil {
				t.Fatal(err)
			}
			if err := Convert(store, prepared); err != nil {
				t.Fatal(err)
			}
		})
	}
}

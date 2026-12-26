package fold

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestSeveralAtOnceDoesEverythingOrStopsAtTheFirstError(t *testing.T) {
	numbers := func(count int, handed *int) func(func(int) error) error {
		return func(hand func(int) error) error {
			for number := range count {
				if err := hand(number); err != nil {
					return err
				}
				*handed++
			}
			return nil
		}
	}
	var sum atomic.Int64
	handed := 0
	if err := SeveralAtOnce(t.Context(), numbers(1000, &handed), func(_ context.Context, number int) error {
		sum.Add(int64(number))
		return nil
	}); err != nil || sum.Load() != 499500 {
		t.Fatalf("sum = %d, %v", sum.Load(), err)
	}

	broken := errors.New("broken")
	handed = 0
	if err := SeveralAtOnce(t.Context(), numbers(1_000_000, &handed), func(_ context.Context, number int) error {
		if number == 10 {
			return broken
		}
		return nil
	}); !errors.Is(err, broken) || handed == 1_000_000 {
		t.Fatalf("%d were handed out: %v", handed, err)
	}
	// The last item, when nothing is left to hand out.
	if err := SeveralAtOnce(t.Context(), numbers(1, &handed), func(context.Context, int) error { return broken }); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	if err := SeveralAtOnce(t.Context(), func(func(int) error) error { return broken }, func(context.Context, int) error { return nil }); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := SeveralAtOnce(ctx, numbers(1, &handed), func(context.Context, int) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

type countingReader struct {
	ObjectReader
	opened atomic.Int64
}

func (r *countingReader) OpenObject(ctx context.Context, object ObjectRef) (io.ReadCloser, error) {
	r.opened.Add(1)
	return r.ObjectReader.OpenObject(ctx, object)
}

// What was rebuilt a moment ago is not rebuilt again. Everything else is, and
// the numbers are the same either way.
func TestDoctorRebuildsOnlyWhatWasNotRebuilt(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "store")
	const files = 12
	for number := range files {
		source := filepath.Join(root, fmt.Sprintf("rollout-%02d.jsonl", number))
		if err := os.WriteFile(source, fmt.Appendf(nil, "{\"value\":\"field value %02d\"}\n", number), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Fold(t.Context(), Session{ID: fmt.Sprintf("file-%02d", number), RolloutPath: source, Archived: true}, FoldOptions{StoreDir: store, Apply: true, FieldThreshold: 4}); err != nil {
			t.Fatal(err)
		}
	}
	doctor := func(rebuilt func(string) bool) (DoctorResult, int64) {
		t.Helper()
		reader := &countingReader{ObjectReader: NewObjectStore(store)}
		result, err := DoctorWithOptions(t.Context(), store, DoctorOptions{Reader: reader, Rebuilt: rebuilt})
		if err != nil {
			t.Fatal(err)
		}
		return result, reader.opened.Load()
	}
	all, opened := doctor(nil)
	if all.ManifestCount != files || all.VerifiedManifestCount != files || all.IssueCount != 0 || opened != int64(all.ObjectReferenceCount) {
		t.Fatalf("%d objects read: %+v", opened, all)
	}
	none, opened := doctor(func(string) bool { return true })
	if opened != 0 || none.VerifiedManifestCount != files || none.ObjectReferenceCount != all.ObjectReferenceCount || none.UniqueObjectCount != all.UniqueObjectCount {
		t.Fatalf("%d objects read again: %+v", opened, none)
	}

	for _, number := range []string{"07", "03"} {
		manifest, err := LoadManifest(store, "file-"+number)
		if err != nil {
			t.Fatal(err)
		}
		// The part in the middle is the value, which no other file has.
		if err := os.WriteFile(NewObjectStore(store).ObjectPath(manifest.Parts[1].Object.SHA256), []byte("damaged"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	damaged, _ := doctor(func(path string) bool { return filepath.Base(path) == "file-01.json" })
	var broken []string
	for _, issue := range damaged.Issues {
		if issue.Scope == "manifest" {
			broken = append(broken, filepath.Base(issue.Path))
		}
	}
	if len(broken) != 2 || broken[0] != "file-03.json" || broken[1] != "file-07.json" || damaged.VerifiedManifestCount != files-2 {
		t.Fatalf("damaged files = %v: %+v", broken, damaged)
	}
}

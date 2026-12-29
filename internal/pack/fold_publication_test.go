package pack

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
)

// Opening a pack pins it for the reader. It need not be the pack that a
// restart or the next build will read when the fold takes the object lock.
func TestFoldAfterThePackDroppedAnObject(t *testing.T) {
	for _, phase := range []string{"published", "head", "marker"} {
		t.Run(phase, func(t *testing.T) {
			ctx, root := t.Context(), t.TempDir()
			value := []byte("bytes shared by a deleted file and a replacement")
			refs := putObjects(t, root, value, []byte("a file that stays"))
			writeManifest(t, root, "deleted", refs[:1])
			writeManifest(t, root, "kept", refs[1:])
			first, err := Build(ctx, root, BuildOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := RetireLoose(ctx, root, RetireLooseOptions{Apply: true}); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(fold.ManifestPath(root, "deleted")); err != nil {
				t.Fatal(err)
			}
			old, err := Open(root, OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer old.Close()
			// A build that started after the deletion finishes or is cut off
			// just before the fold gets its turn.
			stop := errors.New("interrupted")
			options := BuildOptions{Incremental: true}
			if phase == "head" {
				options.AfterPublicationHead = func() error { return stop }
			} else if phase == "marker" {
				options.BeforePublish = func() error { return stop }
			}
			_, err = Build(ctx, root, options)
			if phase == "published" && err != nil || phase != "published" && !errors.Is(err, stop) {
				t.Fatalf("publish second generation: %v", err)
			}
			if phase == "marker" {
				generations, err := filepath.Glob(filepath.Join(root, "packs", "gen-*"))
				if err != nil || len(generations) != 2 {
					t.Fatalf("expected two generations: %v, %v", generations, err)
				}
				for _, dir := range generations {
					if filepath.Base(dir) != first.Generation {
						if _, err := markGenerationPublished(dir, 2, first.Generation); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			source := filepath.Join(root, "source")
			if err := os.WriteFile(source, value, 0o600); err != nil {
				t.Fatal(err)
			}
			session := fold.Session{ID: "replacement", RolloutPath: source, Archived: true}
			_, err = fold.Fold(ctx, session, fold.FoldOptions{StoreDir: root, Apply: true, Opaque: true, ExistingReader: old, RemoveSource: true})
			if err != nil {
				t.Fatal(err)
			}
			if err := old.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := Build(ctx, root, BuildOptions{}); err != nil {
				_, sourceErr := os.Stat(source)
				t.Fatalf("rebuild after replacement: %v (source: %v)", err, sourceErr)
			}
			current, err := Open(root, OpenOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer current.Close()
			target := filepath.Join(root, "restored")
			if _, err := fold.UnfoldWithOptions(ctx, root, session.ID, fold.UnfoldOptions{TargetPath: target, Reader: current}); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(target); err != nil || !bytes.Equal(data, value) {
				t.Fatalf("restored bytes differ: %v", err)
			}
		})
	}
}

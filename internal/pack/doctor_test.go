package pack

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/fold"
)

// The full check works on several files at once. It still reads every object
// and every file, and names whatever is damaged in the same order each time.
func TestDoctorReadsEverythingAndNamesAllDamage(t *testing.T) {
	root := t.TempDir()
	const files, perFile = 6, 100 // more than one batch of objects
	refs := make([][]fold.ObjectRef, files)
	for file := range files {
		refs[file] = putObjects(t, root, uniqueValues(fmt.Sprintf("file-%d", file), perFile)...)
		writeManifest(t, root, fmt.Sprintf("file-%d", file), refs[file])
	}
	buildIncremental(t, root)
	var report DoctorResult
	read := recordVerifiedObjects(t, func() {
		var err error
		if report, err = Doctor(t.Context(), root); err != nil {
			t.Fatal(err)
		}
	})
	if want := digestsOf(refs...); !slices.Equal(read, want) {
		t.Fatalf("%d objects were read, want %d", len(read), len(want))
	}
	if report.IssueCount != 0 || report.VerifiedCount != files*perFile || report.VerifiedManifestCount != files || report.ManifestCount != files {
		t.Fatalf("report = %+v", report)
	}

	// Only a manifest that is still the same counts as rebuilt.
	path := fold.ManifestPath(root, "file-4")
	if !report.Rebuilt(path) || report.Rebuilt(fold.ManifestPath(root, "other")) || (DoctorResult{}).Rebuilt(path) {
		t.Fatal("the report is wrong about what was rebuilt")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if report.Rebuilt(path) {
		t.Fatal("a manifest that was written again counts as rebuilt")
	}

	// One object of file-1 and three of file-4.
	broken := []fold.ObjectRef{refs[1][7], refs[4][0], refs[4][50], refs[4][99]}
	resolver, err := Open(root, OpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range broken {
		object, ok, err := resolver.lookupObject(ref.SHA256)
		if err != nil || !ok {
			t.Fatalf("object %s: %v", ref.SHA256, err)
		}
		pack, err := os.OpenFile(filepath.Join(resolver.directory, object.Blocks[0].Pack), os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, writeErr := pack.WriteAt([]byte("damage"), object.Blocks[0].PackOffset)
		if err := errors.Join(writeErr, pack.Close()); err != nil {
			t.Fatal(err)
		}
	}
	if err := resolver.Close(); err != nil {
		t.Fatal(err)
	}
	first, err := Doctor(t.Context(), root)
	if err != nil {
		t.Fatal(err)
	}
	var objects []string
	for _, issue := range first.Issues[:min(len(broken), len(first.Issues))] {
		objects = append(objects, issue.ObjectSHA256)
	}
	if !slices.Equal(objects, digestsOf(broken)) || first.VerifiedCount != files*perFile-4 {
		t.Fatalf("damaged objects = %v: %+v", objects, first)
	}
	if first.IssueCount != 6 || !strings.Contains(first.Issues[4].Message, "file-1") || !strings.Contains(first.Issues[5].Message, "file-4") || first.VerifiedManifestCount != files-2 {
		t.Fatalf("damaged files: %+v", first)
	}
	second, err := Doctor(t.Context(), root)
	if err != nil || !slices.Equal(first.Issues, second.Issues) {
		t.Fatalf("the same damage is reported differently: %v", err)
	}
}

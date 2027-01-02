package cli

import (
	"bytes"
	"encoding/hex"
	"io"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/codexzstd"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/nativezst"
)

// storedZst is a compressed session whose content is in the store. Only zeros are
// left at path.
type storedZst struct {
	filesystem  *mountfs.Filesystem
	source      *nativezst.Source
	home, store string
	nativeRoot  string
	route, path string
	packed      []byte
	modified    time.Time
}

func newStoredZst(t *testing.T) storedZst {
	t.Helper()
	if !codexzstd.Supported() {
		t.Skip("folded .zst files need cgo")
	}
	filesystem, home, store, _, first := daemonEnrollmentFixture(t, []byte("{}\n"))
	s := storedZst{filesystem: filesystem, home: home, store: store, nativeRoot: filepath.Dir(filepath.Dir(first)),
		route: "/archived_sessions/rollout-packed.jsonl.zst"}
	s.path = filepath.Join(s.nativeRoot, filepath.FromSlash(s.route[1:]))
	// It is only stored if that saves space: here another session says the same.
	random := make([]byte, 200<<10)
	rand.NewChaCha8([32]byte{}).Read(random)
	content := []byte(hex.EncodeToString(random))
	foldFixtureManifest(t, store, "twin", "", content)
	var packed bytes.Buffer
	if err := codexzstd.Encode(t.Context(), &packed, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	s.packed = packed.Bytes()
	if err := os.WriteFile(s.path, s.packed, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(s.path)
	if err != nil {
		t.Fatal(err)
	}
	s.modified = info.ModTime()
	s.source = nativezst.NewSource(store, storePacks{})
	t.Cleanup(func() { _ = s.source.Close() })
	filesystem.SetNativeZstSource(s.source)
	prepared, err := nativezst.Prepare(t.Context(), s.source, s.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := filesystem.ConvertNativeZst(store, prepared); err != nil {
		t.Fatal(err)
	}
	return s
}

// Once its content is in the store, a .zst file reads as zeros in the ordinary
// folder. Folding it there once more would keep the zeros and drop the content.
func TestStoredZstIsNotFoldedAsAnOrdinaryFile(t *testing.T) {
	s := newStoredZst(t)
	if _, offered := candidateKeys(t, s.home, s.nativeRoot, s.store)[s.path]; offered {
		t.Error("it is offered for ordinary folding")
	}
	// Asked for all the same, the service refuses.
	id := writeEnrollmentRequestForTest(t, s.store, s.route, s.path)
	if err := processEnrollmentRequests(t.Context(), s.filesystem, s.home, s.store); err != nil {
		t.Fatal(err)
	}
	if result := readEnrollmentResultForTest(t, s.store, id); !result.Rejected || !strings.Contains(result.Error, "in the store already") {
		t.Errorf("not refused: %+v", result)
	}
	if got := readMountedForTest(t, s.filesystem, s.route); !bytes.Equal(got, s.packed) {
		t.Errorf("it reads back wrong, all zeros: %t", len(bytes.Trim(got, "\x00")) == 0)
	}
}

// Up to v0.6.0-beta.5 a compressed session was emptied although a backup held a
// hard link to it, and the backup read as zeros. It gets its bytes back.
func TestStoredZstWithAnotherNameGetsItsBytesBack(t *testing.T) {
	s := newStoredZst(t)
	backup := filepath.Join(filepath.Dir(s.store), "backup.zst")
	if err := os.Link(s.path, backup); err != nil {
		t.Fatal(err)
	}
	folder := &nativeZstFolder{filesystem: s.filesystem, source: s.source, store: s.store, diagnostics: io.Discard, skipped: loadNativeZstSkips(s.store)}
	for range 2 { // and then it stays as it is
		if err := folder.pass(t.Context()); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{s.path, backup} {
			if got, err := os.ReadFile(name); err != nil || !bytes.Equal(got, s.packed) {
				t.Fatalf("%s does not hold its bytes, %v", filepath.Base(name), err)
			}
		}
	}
	if info, err := os.Lstat(s.path); err != nil || !info.ModTime().Equal(s.modified) {
		t.Errorf("another time of change: %v", err)
	}
	if got := readMountedForTest(t, s.filesystem, s.route); !bytes.Equal(got, s.packed) {
		t.Error("the mount shows something else")
	}
}

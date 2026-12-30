package cli

import (
	"bytes"
	"encoding/hex"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/codexzstd"
	"github.com/jstar0/codexfold/internal/nativezst"
)

// Once its content is in the store, a .zst file reads as zeros in the ordinary
// folder. Folding it there once more would keep the zeros and drop the content.
func TestStoredZstIsNotFoldedAsAnOrdinaryFile(t *testing.T) {
	if !codexzstd.Supported() {
		t.Skip("folded .zst files need cgo")
	}
	filesystem, home, store, _, first := daemonEnrollmentFixture(t, []byte("{}\n"))
	nativeRoot := filepath.Dir(filepath.Dir(first))
	route := "/archived_sessions/rollout-packed.jsonl.zst"
	path := filepath.Join(nativeRoot, filepath.FromSlash(route[1:]))
	// It is only stored if that saves space: here another session says the same.
	random := make([]byte, 200<<10)
	rand.NewChaCha8([32]byte{}).Read(random)
	content := []byte(hex.EncodeToString(random))
	foldFixtureManifest(t, store, "twin", "", content)
	var packed bytes.Buffer
	if err := codexzstd.Encode(t.Context(), &packed, bytes.NewReader(content), int64(len(content))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, packed.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	source := nativezst.NewSource(store, storePacks{})
	t.Cleanup(func() { _ = source.Close() })
	filesystem.SetNativeZstSource(source)
	prepared, err := nativezst.Prepare(t.Context(), source, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := filesystem.ConvertNativeZst(store, prepared); err != nil {
		t.Fatal(err)
	}
	if _, offered := candidateKeys(t, home, nativeRoot, store)[path]; offered {
		t.Error("it is offered for ordinary folding")
	}
	// Asked for all the same, the service refuses.
	id := writeEnrollmentRequestForTest(t, store, route, path)
	if err := processEnrollmentRequests(t.Context(), filesystem, home, store); err != nil {
		t.Fatal(err)
	}
	if result := readEnrollmentResultForTest(t, store, id); !result.Rejected || !strings.Contains(result.Error, "in the store already") {
		t.Errorf("not refused: %+v", result)
	}
	if got := readMountedForTest(t, filesystem, route); !bytes.Equal(got, packed.Bytes()) {
		t.Errorf("it reads back wrong, all zeros: %t", len(bytes.Trim(got, "\x00")) == 0)
	}
}

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/jstar0/codexfold/internal/nativezst"
	"github.com/jstar0/codexfold/internal/storage"
)

// A client that compresses a session can leave the folded original where it
// was. The report then has both copies on disk but one session's content.
func TestStorageReportCountsASessionWithACompressedCopyOnce(t *testing.T) {
	needsMount(t)
	ctx := context.Background()
	content := bytes.Repeat([]byte("{\"type\":\"event_msg\",\"payload\":\"the same session twice\"}\n"), 2000)
	filesystem, home, store, route, nativePath := daemonEnrollmentFixture(t, content)
	nativeRoot := filepath.Join(home, "fold-native")
	id := writeEnrollmentRequestForTest(t, store, route, nativePath)
	if err := processEnrollmentRequests(ctx, filesystem, home, store); err != nil {
		t.Fatal(err)
	}
	if result := readEnrollmentResultForTest(t, store, id); !result.Committed {
		t.Fatalf("not folded: %+v", result)
	}
	report := func() storage.Inventory {
		t.Helper()
		inventory, err := withNativeFootprint(nativeRoot, storage.Scan)(ctx, storage.Options{StoreDir: store, AllowMetadataIssues: true})
		if err != nil {
			t.Fatal(err)
		}
		return inventory
	}
	alone := report()

	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderCRC(false))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	compress := func(name string, content []byte) {
		t.Helper()
		path := filepath.Join(nativeRoot, "archived_sessions", name)
		if err := os.WriteFile(path, encoder.EncodeAll(content, nil), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	twin := filepath.Base(nativePath) + ".zst"

	compress(twin, content)
	both := report()
	if both.LogicalSessionBytes != alone.LogicalSessionBytes {
		t.Fatalf("a compressed copy changed the session content from %d to %d bytes", alone.LogicalSessionBytes, both.LogicalSessionBytes)
	}
	if both.TotalPhysicalBytes <= alone.TotalPhysicalBytes {
		t.Fatalf("the compressed copy's disk space is missing: %d then %d", alone.TotalPhysicalBytes, both.TotalPhysicalBytes)
	}

	// The folded copy went on after the compressed one was written.
	compress(twin, content[:len(content)/2])
	if got := report().LogicalSessionBytes; got != alone.LogicalSessionBytes {
		t.Fatalf("an older compressed copy: %d bytes, want %d", got, alone.LogicalSessionBytes)
	}
	// The compressed copy is the longer one.
	compress(twin, append(bytes.Clone(content), "more\n"...))
	if got, want := report().LogicalSessionBytes, alone.LogicalSessionBytes+int64(len("more\n")); got != want {
		t.Fatalf("a longer compressed copy: %d bytes, want %d", got, want)
	}

	compress(twin, content)
	compress("another-session.jsonl.zst", content)
	if got, want := report().LogicalSessionBytes, alone.LogicalSessionBytes+int64(len(content)); got != want {
		t.Fatalf("a different session: %d bytes, want %d", got, want)
	}
}

func TestDistinctSessionBytes(t *testing.T) {
	plain := func(bytes int64) nativezst.Content { return nativezst.Content{Bytes: bytes} }
	compressed := func(bytes int64) nativezst.Content { return nativezst.Content{Bytes: bytes, Compressed: true} }
	type files = map[string]nativezst.Content
	cases := []struct {
		name   string
		stored map[string]int64
		native files
		want   int64
	}{
		{"different sessions", map[string]int64{"s/a.jsonl": 5}, files{"s/b.jsonl": plain(10), "s/c.jsonl.zst": compressed(20)}, 35},
		{"compressed copy", map[string]int64{"s/a.jsonl": 10}, files{"s/a.jsonl.zst": compressed(10)}, 10},
		{"any names", map[string]int64{"s/2027": 10}, files{"s/2027.pack": compressed(10)}, 10},
		{"folded copy is longer", map[string]int64{"s/a.jsonl": 15}, files{"s/a.jsonl.zst": compressed(10)}, 15},
		{"compressed copy is longer", map[string]int64{"s/a.jsonl": 10}, files{"s/a.jsonl.zst": compressed(15)}, 15},
		{"neither copy is folded", nil, files{"s/a.jsonl": plain(10), "s/a.jsonl.zst": compressed(10)}, 10},
		{"original still in the tree", map[string]int64{"s/a.jsonl": 10}, files{"s/a.jsonl": plain(10), "s/a.jsonl.zst": compressed(10)}, 10},
		{"uncompressed neighbour", map[string]int64{"s/a.jsonl": 10}, files{"s/a.jsonl.bak": plain(10)}, 20},
		{"compressed neighbours", nil, files{"s/a": compressed(10), "s/a.1": compressed(10)}, 20},
		{"archived, compressed copy stayed", map[string]int64{"archived/a.jsonl": 12}, files{"s/2026/a.jsonl.zst": compressed(10)}, 12},
		{"archived, every copy stayed", map[string]int64{"archived/a.jsonl": 12}, files{"archived/a.jsonl.zst": compressed(12), "s/2026/a.jsonl": plain(10), "s/2026/a.jsonl.zst": compressed(10)}, 12},
		{"archived, both compressed", nil, files{"s/2026/a.jsonl.zst": compressed(10), "archived/a.jsonl.zst": compressed(10)}, 10},
		{"a name one folder reuses", map[string]int64{"s/x/thread": 10, "s/y/thread": 20}, files{"archived/thread": plain(30)}, 60},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := distinctSessionBytes(test.stored, test.native); got != test.want {
				t.Fatalf("distinctSessionBytes = %d, want %d", got, test.want)
			}
		})
	}
}

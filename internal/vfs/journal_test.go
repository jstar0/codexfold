package vfs

import (
	"bytes"
	"context"
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/jstar0/codexfold/internal/storage"
)

// A power failure or a full disk can leave the last line of the journal
// unfinished, wherever it stops. The file stays readable and writable.
func TestAnUnfinishedJournalLineIsNoRecord(t *testing.T) {
	stop := errors.New("stop")
	for _, phase := range []string{"before-publish", "after-file-publish", ""} {
		for _, cut := range []int{1, 2, 100, -1} {
			root := t.TempDir()
			manifest, reader, source := sessionFixture(t, root)
			session := openFixtureSession(t, root, manifest, reader, func(at string) error {
				if at == phase {
					return stop
				}
				return nil
			})
			writer, err := session.OpenWriter()
			if err != nil {
				t.Fatal(err)
			}
			want := bytes.Clone(source)
			if _, err := session.ensureBacking(context.Background()); err != nil && !errors.Is(err, stop) {
				t.Fatal(err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			path := journalPath(session.directory)
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			start := bytes.LastIndexByte(data[:len(data)-1], '\n') + 1
			end := len(data) - cut
			if cut < 0 {
				end = start + 1
			}
			if err := os.Truncate(path, int64(end)); err != nil {
				t.Fatal(err)
			}
			if _, err := storage.Scan(context.Background(), storage.Options{StoreDir: root}); err != nil {
				t.Fatalf("stopped %q, cut %d: count the store: %v", phase, cut, err)
			}

			reopened := openFixtureSession(t, root, manifest, reader, nil)
			wantSession(t, reopened, want)
			writer, err = reopened.OpenWriter()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := writer.WriteAt(context.Background(), []byte("YZ"), 1); err != nil {
				t.Fatalf("stopped %q, cut %d: write: %v", phase, cut, err)
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			copy(want[1:], "YZ")
			wantSession(t, openFixtureSession(t, root, manifest, reader, nil), want)
		}
	}
}

// Half a record fits and the rest does not. The write fails, the file stays as
// it is, and once there is room everything goes on.
func TestAJournalRecordThatDoesNotFitLeavesNoTrace(t *testing.T) {
	for round := range 8 {
		failing, restart := round/2+1, round%2 == 1
		root := t.TempDir()
		manifest, reader, source := sessionFixture(t, root)
		session := openFixtureSession(t, root, manifest, reader, nil)
		writer, err := session.OpenWriter()
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		journalWrite = func(file *os.File, data []byte, offset int64) (int, error) {
			if count++; count < failing {
				return file.WriteAt(data, offset)
			}
			n, _ := file.WriteAt(data[:len(data)/2], offset)
			return n, syscall.ENOSPC
		}
		_, err = writer.WriteAt(context.Background(), []byte("X"), 0)
		journalWrite = (*os.File).WriteAt
		if !errors.Is(err, syscall.ENOSPC) {
			t.Fatalf("record %d: write = %v", failing, err)
		}
		if records, err := readJournal(session.directory); err != nil || len(records) != failing-1 {
			t.Fatalf("record %d: journal has %d records, %v", failing, len(records), err)
		}
		wantSession(t, session, source)
		if restart {
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			again := openFixtureSession(t, root, manifest, reader, nil)
			wantSession(t, again, source)
			if writer, err = again.OpenWriter(); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := writer.WriteAt(context.Background(), []byte("X"), 0); err != nil {
			t.Fatalf("record %d: write once there is room: %v", failing, err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		wantSession(t, openFixtureSession(t, root, manifest, reader, nil), append([]byte("X"), source[1:]...))
	}
}

func wantSession(t *testing.T, session *Session, want []byte) {
	t.Helper()
	reader, err := session.OpenReader()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if got := readHandle(t, reader); !bytes.Equal(got, want) {
		t.Fatalf("content %q, want %q", got, want)
	}
}

package cli

import (
	"context"
	"os"
	"testing"
)

// The daemon may load a file again after it was folded and before its objects
// are packed. When the loose objects go after that, a program can still read and
// change the file before the daemon has noticed the new pack.
func TestAFileLoadedBeforeItsPackStaysReadableAndWritable(t *testing.T) {
	needsMount(t)
	content := madeUpRecords(1, 400<<10)
	filesystem, home, store, route, native := daemonEnrollmentFixture(t, content)
	id := writeEnrollmentRequestForTest(t, store, route, native)
	if err := processEnrollmentRequests(context.Background(), filesystem, home, store); err != nil {
		t.Fatal(err)
	}
	if result := readEnrollmentResultForTest(t, store, id); !result.Committed {
		t.Fatalf("fold = %+v", result)
	}
	file := &foldedFile{t: t, filesystem: filesystem, home: home, store: store, route: route, content: content}
	file.reload()
	file.run("pack", "build")
	file.run("pack", "retire-loose", "--apply")

	reader, errno := filesystem.Open(route, os.O_RDONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	writer, errno := filesystem.Open(route, os.O_WRONLY)
	if errno != 0 {
		t.Fatal(errno)
	}
	defer filesystem.Release(reader)
	if n, errno := filesystem.Write(writer, []byte("XYZ"), 16384); errno != 0 || n != 3 {
		t.Fatalf("write %d, %v", n, errno)
	}
	copy(content[16384:], "XYZ")
	got := make([]byte, len(content)+1)
	if n, errno := filesystem.Read(reader, got, 0); errno != 0 || string(got[:n]) != string(content) {
		t.Fatalf("read %d of %d bytes, %v", n, len(content), errno)
	}
	if errno := filesystem.Release(writer); errno != 0 {
		t.Fatal(errno)
	}
	file.reload()
	if n, errno := filesystem.Read(reader, got, 0); errno != 0 || string(got[:n]) != string(content) {
		t.Fatalf("read %d of %d bytes after reloading, %v", n, len(content), errno)
	}
}

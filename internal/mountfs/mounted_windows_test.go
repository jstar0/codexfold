//go:build !cgo

package mountfs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/junction"
	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/windows"
)

// mountForTest mounts filesystem in a folder of its own, or skips the test where
// WinFsp is missing or may not register a mount.
func mountForTest(t *testing.T, filesystem *Filesystem) string {
	t.Helper()
	if os.Getenv("CODEXFOLD_RUN_WINFSP_TEST") == "" {
		t.Skip("set CODEXFOLD_RUN_WINFSP_TEST=1 to mount with WinFsp")
	}
	mountPoint := filepath.Join(t.TempDir(), "mount")
	if err := os.Mkdir(mountPoint, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() { stopped <- Mount(ctx, HostOptions{MountPoint: mountPoint, Filesystem: filesystem}) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-stopped:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("mount ended with %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Error("the mount did not stop")
			return
		}
		// Windows closes files late, and never once the mount is gone. The
		// service ends at that point; a test has to close them.
		filesystem.mu.RLock()
		left := slices.Collect(maps.Keys(filesystem.handles))
		filesystem.mu.RUnlock()
		for _, handle := range left {
			filesystem.Release(handle)
		}
	})
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.ReadFile(filepath.Join(mountPoint, mountid.Path)); err == nil {
			return mountPoint
		}
		select {
		case err := <-stopped:
			stopped <- nil
			t.Fatalf("mount: %v", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the mount did not appear")
		}
	}
}

// What Codex does with a folded session, through Windows itself.
func TestWindowsMountReadsAndWritesAFoldedSession(t *testing.T) {
	filesystem, _, _, route, original := namespaceFixture(t)
	mountPoint := mountForTest(t, filesystem)
	path := filepath.Join(mountPoint, filepath.FromSlash(route))
	expect := func(step, path string, want []byte) {
		t.Helper()
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: read %d bytes, want %d (%v)", step, len(got), len(want), err)
		}
	}
	expect("folded", path, original)
	expect("other case", strings.ToUpper(path), original)

	// Codex asks for the real path of a session before it resumes it.
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var name [1024]uint16
	n, err := windows.GetFinalPathNameByHandle(windows.Handle(file.Fd()), &name[0], uint32(len(name)), 0)
	if closeErr := file.Close(); err != nil || closeErr != nil {
		t.Fatalf("real path: %v %v", err, closeErr)
	}
	if real := windows.UTF16ToString(name[:n]); !strings.EqualFold(strings.TrimPrefix(real, `\\?\`), path) {
		t.Fatalf("real path = %s, want %s", real, path)
	}

	want := append(bytes.Clone(original), "appended\n"...)
	file, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr := io.WriteString(file, "appended\n")
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		t.Fatal(err)
	}
	expect("appended", path, want)

	file, err = os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, writeErr = file.WriteAt([]byte("XY"), 3)
	copy(want[3:], "XY")
	want = want[:len(want)-4]
	if err := errors.Join(writeErr, file.Truncate(int64(len(want))), file.Close()); err != nil {
		t.Fatal(err)
	}
	expect("overwritten and cut", path, want)

	// Archiving moves the file while Codex may still have it open.
	if err := os.MkdirAll(filepath.Join(mountPoint, "archived_sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	archived := filepath.Join(mountPoint, "archived_sessions", filepath.Base(path))
	if err := os.Rename(path, archived); err != nil {
		t.Fatal(err)
	}
	expect("archived", archived, want)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the old name is still there: %v", err)
	}
}

// A program that lists the volumes makes Windows drop a mount it cannot name.
// Folding asks the native file, not the mount, whether somebody writes to it.
// A session that the service could not load, as on a full disk, must not look
// deleted: a program would forget it or put a new file in its place.
func TestWindowsMountListsAFileThatCannotBeLoaded(t *testing.T) {
	root := t.TempDir()
	native, store := filepath.Join(root, "native"), filepath.Join(root, "store")
	for _, folder := range []string{filepath.Join(native, "sessions"), filepath.Join(store, "fs")} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	start := func() *Filesystem {
		t.Helper()
		filesystem := NewCanonical()
		filesystem.SetNativeRoot(native)
		if err := filesystem.SetManagedStore(store); err != nil {
			t.Fatal(err)
		}
		return filesystem
	}
	name, content := "/sessions/day/a.jsonl", []byte("folded\n")
	if err := start().PublishRouteBackfill(map[string]string{"a": name}, nil, true); err != nil {
		t.Fatal(err)
	}
	filesystem := start()
	t.Cleanup(func() { filesystem.CloseSessions() })
	path := filepath.Join(mountForTest(t, filesystem), filepath.FromSlash(name))
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 || entries[0].Name() != "a.jsonl" || !entries[0].Type().IsRegular() {
		t.Fatalf("the folder lists %v (%v)", entries, err)
	}
	for _, flags := range []int{os.O_RDONLY, os.O_WRONLY | os.O_CREATE, os.O_WRONLY | os.O_CREATE | os.O_EXCL} {
		file, err := os.OpenFile(path, flags, 0o600)
		if err == nil {
			_ = file.Close()
		}
		if err == nil || errors.Is(err, os.ErrNotExist) {
			t.Fatalf("open with %#x: %v", flags, err)
		}
	}
	if err := filesystem.UpsertSessionAt("a", name, mountSessionFixture(t, "a", content)); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, content) {
		t.Fatalf("after loading: %q (%v)", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != int64(len(content)) {
		t.Fatalf("after loading: %v (%v)", info, err)
	}
}

func TestWindowsMountShowsItsWritersOnTheNativeFile(t *testing.T) {
	filesystem, _, native, _, _ := namespaceFixture(t)
	route := "/sessions/2026/10/15/plain.jsonl"
	nativePath := nativePathFromRoot(native, route)
	if err := os.WriteFile(nativePath, []byte("plain\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(mountForTest(t, filesystem), filepath.FromSlash(route))
	name, err := windows.UTF16PtrFromString(nativePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		what  string
		flags int
		want  error
	}{
		{"a reader", os.O_RDONLY, nil},
		{"a writer", os.O_WRONLY | os.O_APPEND, windows.ERROR_SHARING_VIOLATION},
	} {
		file, err := os.OpenFile(path, step.flags, 0)
		if err != nil {
			t.Fatal(err)
		}
		handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_DELETE,
			nil, windows.OPEN_EXISTING, 0, 0)
		if err == nil {
			_ = windows.CloseHandle(handle)
		}
		if closeErr := file.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
		if !errors.Is(err, step.want) {
			t.Fatalf("%s: %v, want %v", step.what, err, step.want)
		}
	}
}

func TestWindowsMountSurvivesListingTheVolumes(t *testing.T) {
	filesystem, _, _, route, original := namespaceFixture(t)
	mountPoint := mountForTest(t, filesystem)
	if out, err := exec.Command("mountvol").CombinedOutput(); err != nil {
		t.Fatalf("mountvol: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(mountPoint, filepath.FromSlash(route))); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("the mount is gone: %v", err)
	}
}

// More files than WinFsp has threads are deleted at the same moment.
func TestWindowsMountSurvivesDeletingManyFilesAtOnce(t *testing.T) {
	filesystem, _, _, route, original := namespaceFixture(t)
	path := filepath.Join(mountForTest(t, filesystem), filepath.FromSlash(route))
	const files = 64
	for range 5 {
		var handles []windows.Handle
		for number := range files {
			name, err := windows.UTF16PtrFromString(filepath.Join(filepath.Dir(path), fmt.Sprintf("temporary-%d", number)))
			if err != nil {
				t.Fatal(err)
			}
			handle, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_DELETE,
				nil, windows.CREATE_NEW, windows.FILE_FLAG_DELETE_ON_CLOSE, 0)
			if err != nil {
				t.Fatal(err)
			}
			handles = append(handles, handle)
		}
		// Longer than the second for which WinFsp remembers them by default.
		time.Sleep(1200 * time.Millisecond)
		closed := make(chan error, files)
		for _, handle := range handles {
			go func() { closed <- windows.CloseHandle(handle) }()
		}
		for range files {
			select {
			case err := <-closed:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the mount is frozen")
			}
		}
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("left behind: %v (%v)", entries, err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("the folded session changed: %v", err)
	}
}

// WinFsp remembers the size and times of what is open. Sizes and listings must be
// right at once all the same. The time that is asked for by path may be older
// until the file or folder is closed.
func TestWindowsMountShowsChangesToOpenFiles(t *testing.T) {
	filesystem, _, _, route, original := namespaceFixture(t)
	path := filepath.Join(mountForTest(t, filesystem), filepath.FromSlash(route))
	folder := filepath.Dir(path)
	past := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := os.Chtimes(path, past, past); err != nil {
		t.Fatal(err)
	}
	folderBefore, err := os.Stat(folder)
	if err != nil {
		t.Fatal(err)
	}
	var held []*os.File
	for _, name := range []string{path, folder} {
		file, err := os.Open(name)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		held = append(held, file)
	}
	time.Sleep(50 * time.Millisecond)
	writer, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	if _, err := writer.WriteString("more"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "new"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	size := int64(len(original) + 4)
	if info, err := held[0].Stat(); err != nil || info.Size() != size {
		t.Fatalf("the first handle: %v, %v", info, err)
	}
	if info, err := os.Stat(path); err != nil || info.Size() != size {
		t.Fatalf("by path: %v, %v", info, err)
	}
	entries, err := os.ReadDir(folder)
	if err != nil || len(entries) != 2 {
		t.Fatalf("listing: %v, %v", entries, err)
	}
	for _, entry := range entries {
		if entry.Name() != filepath.Base(path) {
			continue
		}
		if info, err := entry.Info(); err != nil || info.Size() != size || !info.ModTime().After(past) {
			t.Fatalf("in the listing: %v, %v", info, err)
		}
	}
	for _, file := range append(held, writer) {
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	// WinFsp forgets a file a moment after its last handle is closed.
	deadline := time.Now().Add(5 * time.Second)
	for {
		file, fileErr := os.Stat(path)
		parent, parentErr := os.Stat(folder)
		if fileErr != nil || parentErr != nil {
			t.Fatal(fileErr, parentErr)
		}
		if file.ModTime().After(past) && parent.ModTime().After(folderBefore.ModTime()) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after closing: file %v, folder %v", file.ModTime(), parent.ModTime())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRecoverStaleMountOnlyRemovesADeadCodexFoldMount(t *testing.T) {
	const gone = `Volume{00000000-dead-dead-dead-000000000000}`
	root := t.TempDir()
	elsewhere := filepath.Join(root, "elsewhere")
	if err := os.WriteFile(filepath.Join(mkdir(t, elsewhere), "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, target, label string
		removed             bool
	}{
		{"named by CodexFold", `\??\` + gone + `\`, mountLabel, true},
		{"left by WinFsp", `\Device\` + gone, "", true},
		{"left by WinFsp, with a backslash", `\Device\` + gone + `\`, "", true},
		{"volume of someone else", `\??\` + gone + `\`, "", false},
		{"folder of someone else", `\??\` + elsewhere, "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			mountPoint := mkdir(t, filepath.Join(t.TempDir(), "mount"))
			if err := junction.Set(mountPoint, test.target, test.label); err != nil {
				t.Fatal(err)
			}
			err := recoverStaleMount(mountPoint)
			_, statErr := os.Lstat(mountPoint)
			if removed := errors.Is(statErr, os.ErrNotExist); removed != test.removed || (err == nil) != test.removed {
				t.Fatalf("removed=%t err=%v, want removed=%t", removed, err, test.removed)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(elsewhere, "file")); err != nil {
		t.Fatalf("the folder a link leads to was touched: %v", err)
	}
	ordinary := mkdir(t, filepath.Join(root, "ordinary"))
	if err := recoverStaleMount(ordinary); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ordinary); err != nil {
		t.Fatalf("an ordinary folder was removed: %v", err)
	}
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

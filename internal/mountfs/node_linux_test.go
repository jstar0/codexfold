package mountfs

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/jstar0/codexfold/internal/vfs"
)

// mountedCanonical is a mount set up as the service does it.
type mountedCanonical struct {
	t          *testing.T
	filesystem *Filesystem
	mount      string
	native     string
	sessions   string
	stop       func()
}

func mountCanonical(t *testing.T) mountedCanonical {
	t.Helper()
	requireRealFuse3(t)
	root := t.TempDir()
	m := mountedCanonical{t: t, mount: filepath.Join(root, "mount"), native: filepath.Join(root, "native")}
	for _, directory := range []string{m.mount, filepath.Join(m.native, "sessions", "2026"), filepath.Join(m.native, "archived_sessions"), filepath.Join(root, "store", "fs")} {
		if err := os.MkdirAll(directory, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m.sessions = filepath.Join(m.mount, "sessions", "2026")
	m.filesystem = NewCanonical()
	m.filesystem.SetNativeRoot(m.native)
	if err := m.filesystem.SetManagedStore(filepath.Join(root, "store")); err != nil {
		t.Fatal(err)
	}
	m.filesystem.SetSessionDeletionPublisher(func(vfs.SessionState, string) error { return nil })
	m.stop = startRealFuse3Mount(t, m.mount, m.filesystem)
	t.Cleanup(func() {
		m.stop()
		waitForRealFuse3Unmount(t, m.mount)
	})
	return m
}

// fold moves a file into the store while it is mounted, as the service does.
func (m mountedCanonical) fold(t *testing.T, id, name string) {
	t.Helper()
	if err := m.tryFold(t, id, name, 5*time.Second); err != nil {
		t.Fatal(err)
	}
}

func (m mountedCanonical) tryFold(t *testing.T, id, name string, patience time.Duration) error {
	t.Helper()
	info, err := os.Stat(filepath.Join(m.native, name))
	if err != nil {
		// FoldNativeReplacements folds whatever waits for it, also for others.
		if _, _, errno := m.filesystem.sessionForPath(name); errno == 0 {
			return nil
		}
		t.Fatal(err)
	}
	prepare := func(_ context.Context, source, id string) (*vfs.Session, io.Closer, error) {
		content, err := os.ReadFile(source)
		if err != nil {
			return nil, nil, err
		}
		if len(content) == 0 {
			return nil, nil, errors.New("the fixture cannot fold an empty file")
		}
		return mountSessionFixture(m.t, id, content), io.NopCloser(nil), nil
	}
	// The kernel tells the mount a little later that a file was closed.
	for deadline := time.Now().Add(patience); ; time.Sleep(time.Millisecond) {
		m.filesystem.mu.RLock()
		replacement := m.filesystem.managedNamespace.Native[name]
		m.filesystem.mu.RUnlock()
		if replacement {
			err = m.filesystem.FoldNativeReplacements(t.Context(), prepare)
		} else {
			err = m.filesystem.EnrollNativeFile(t.Context(), id, name, NativeFileIdentity(info), EnrollOptions{Prepare: prepare})
		}
		if _, _, errno := m.filesystem.sessionForPath(name); errno == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s is not folded: %w", name, err)
		}
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func wantContent(t *testing.T, path, want string) {
	t.Helper()
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("%s holds %q (%v), want %q", filepath.Base(path), got, err, want)
	}
}

func inode(t *testing.T, info os.FileInfo) *syscall.Stat_t {
	t.Helper()
	return info.Sys().(*syscall.Stat_t)
}

func TestMountFoldsAKnownFileInPlace(t *testing.T) {
	m := mountCanonical(t)
	path := filepath.Join(m.sessions, "a.jsonl")
	write(t, path, "one\ntwo\n")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	m.fold(t, "a", "/sessions/2026/a.jsonl")
	after, err := os.Stat(path)
	if err != nil || inode(t, after).Ino != inode(t, before).Ino {
		t.Fatalf("folding changed the inode number: %v", err)
	}
	wantContent(t, path, "one\ntwo\n")
}

func TestMountSharesOneWriterAmongPrograms(t *testing.T) {
	m := mountCanonical(t)
	path := filepath.Join(m.sessions, "a.jsonl")
	write(t, path, "0\n")
	m.fold(t, "a", "/sessions/2026/a.jsonl")
	var files []*os.File
	want := "0\n"
	for index := range 4 {
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatalf("writer %d: %v", index, err)
		}
		defer file.Close()
		files = append(files, file)
	}
	for round := range 20 {
		line := fmt.Sprintf("%d\n", round)
		if _, err := files[round%4].WriteString(line); err != nil {
			t.Fatal(err)
		}
		want += line
	}
	for _, file := range files {
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	wantContent(t, path, want)
	// The kernel reports a close late; the next open must not notice.
	for round := range 200 {
		file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
		if err != nil {
			t.Fatalf("open %d right after a close: %v", round, err)
		}
		defer file.Close()
		if _, err := file.WriteString("x"); err != nil {
			t.Fatal(err)
		}
		want += "x"
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	wantContent(t, path, want)
}

// A program that keeps a folded file open while it becomes an ordinary file
// again must see what is written later. The kernel also believes a reader about
// where the file ends, and would put the next append there.
func TestMountUnfoldsAnOpenFile(t *testing.T) {
	m := mountCanonical(t)
	path, native := filepath.Join(m.sessions, "a.jsonl"), filepath.Join(m.native, "sessions", "2026", "a.jsonl")
	write(t, path, "one\n")
	m.fold(t, "a", "/sessions/2026/a.jsonl")
	reader, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := m.filesystem.RemoveSessionWithCommit("a", func() error { return os.WriteFile(native, []byte("one\n"), 0o600) }); err != nil {
		t.Fatal(err)
	}
	if err := m.filesystem.ForgetManagedName("a"); err != nil {
		t.Fatal(err)
	}
	writer, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	want := "one\n"
	for round := range 3 {
		line := fmt.Sprintf("line %d\n", round)
		if _, err := writer.WriteString(line); err != nil {
			t.Fatal(err)
		}
		want += line
		if err := unix.Fadvise(int(reader.Fd()), 0, 0, unix.FADV_DONTNEED); err != nil {
			t.Fatal(err)
		}
		got := make([]byte, 100)
		if n, _ := reader.ReadAt(got, 0); string(got[:n]) != want {
			t.Errorf("the open file reads %q, want %q", got[:n], want)
		}
		if got, err := os.ReadFile(native); err != nil || string(got) != want {
			t.Fatalf("the ordinary file holds %q (%v), want %q", got, err, want)
		}
	}
}

func TestMountKeepsDeletedAndReplacedFilesOpen(t *testing.T) {
	m := mountCanonical(t)
	for _, folded := range []bool{false, true} {
		t.Run("folded="+strconv.FormatBool(folded), func(t *testing.T) {
			name := fmt.Sprintf("%t.jsonl", folded)
			path := filepath.Join(m.sessions, name)
			write(t, path, "old\n")
			if folded {
				m.fold(t, "deleted", "/sessions/2026/"+name)
			}
			file, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			if err := os.Remove(path); err != nil {
				t.Fatalf("delete an open file: %v", err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("still there: %v", err)
			}
			if _, err := file.WriteString("more\n"); err != nil {
				t.Fatalf("write to a deleted file: %v", err)
			}
			info, err := file.Stat()
			if err != nil || info.Size() != 9 || inode(t, info).Nlink != 0 {
				t.Fatalf("deleted file: %+v %v", info, err)
			}
			got := make([]byte, 16)
			n, err := file.ReadAt(got, 0)
			if err != io.EOF || string(got[:n]) != "old\nmore\n" {
				t.Fatalf("deleted file reads %q: %v", got[:n], err)
			}

			write(t, path, "new\n")
			if n, _ := file.ReadAt(got, 0); string(got[:n]) != "old\nmore\n" {
				t.Fatalf("the deleted file became the new one: %q", got[:n])
			}
			wantContent(t, path, "new\n")
		})
	}

	target, source := filepath.Join(m.sessions, "target.jsonl"), filepath.Join(m.sessions, "source.jsonl")
	write(t, target, "target\n")
	write(t, source, "source\n")
	open, err := os.Open(target)
	if err != nil {
		t.Fatal(err)
	}
	defer open.Close()
	if err := os.Rename(source, target); err != nil {
		t.Fatal(err)
	}
	wantContent(t, target, "source\n")
	if got, err := io.ReadAll(open); err != nil || string(got) != "target\n" {
		t.Fatalf("the replaced file reads %q: %v", got, err)
	}
}

// Every program that looks a file up while another one renames or deletes it
// must find a file that is there, and what is written must stay in it.
func TestMountNeverConfusesTwoFiles(t *testing.T) {
	// The kernel then asks for a name each time, also during a rename.
	defer func(usual time.Duration) { remember = usual }(remember)
	remember = 0
	m := mountCanonical(t)
	target, source := filepath.Join(m.sessions, "target.jsonl"), filepath.Join(m.sessions, "source.jsonl")
	write(t, target, "0\n")
	defer otherProgram(t, "look up", m.sessions)()
	for deadline, round := time.Now().Add(3*time.Second), 1; time.Now().Before(deadline); round++ {
		// As programs replace a file: write a new one and rename it.
		write(t, source, fmt.Sprintf("%d\n", round))
		if err := os.Rename(source, target); err != nil {
			t.Fatal(err)
		}
		file, err := os.OpenFile(target, os.O_WRONLY|os.O_APPEND, 0)
		if err != nil {
			t.Fatalf("round %d: open a file that is there: %v", round, err)
		}
		defer file.Close()
		if _, err := file.WriteString("appended\n"); err != nil {
			t.Fatal(err)
		}
		wantContent(t, target, fmt.Sprintf("%d\nappended\n", round))

		// Delete a file that is still open for writing, and use the name again.
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		write(t, target, "again\n")
		if _, err := file.WriteString("to the deleted file\n"); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
		wantContent(t, target, "again\n")
	}
}

// The disk gives the inode number of an ordinary file that was folded to the
// next new file.
func TestMountGivesEveryFileItsOwnNumber(t *testing.T) {
	m := mountCanonical(t)
	numbers := map[uint64]string{}
	for index := range 20 {
		name := fmt.Sprintf("%d.jsonl", index)
		path := filepath.Join(m.sessions, name)
		write(t, path, name)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		number := inode(t, info).Ino
		if other, taken := numbers[number]; taken {
			t.Fatalf("%s and %s have the number %d", name, other, number)
		}
		numbers[number] = name
		m.fold(t, fmt.Sprintf("s%d", index), "/sessions/2026/"+name)
	}
}

func TestMountCreatesReadOnlyFiles(t *testing.T) {
	m := mountCanonical(t)
	path := filepath.Join(m.sessions, "read-only")
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("content\n"); err != nil {
		t.Fatal(err)
	}
	wantContent(t, path, "content\n")
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o400 {
		t.Fatalf("%v %v", info, err)
	}
}

func TestMountKeepsAttributes(t *testing.T) {
	m := mountCanonical(t)
	path := filepath.Join(m.sessions, "a.jsonl")
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString("content\n"); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	when := time.Unix(1_700_000_000, 123_456_789)
	for _, folded := range []bool{false, true} {
		if folded {
			m.fold(t, "a", "/sessions/2026/a.jsonl")
		}
		if info, err := os.Stat(path); folded && (err != nil || info.Mode().Perm() != 0o600 || !info.ModTime().Equal(when)) {
			t.Fatalf("folding changed the file: %v %v %v", info.Mode(), info.ModTime(), err)
		}
		for _, mode := range []os.FileMode{0o640, 0o600} {
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, when, when); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil || info.Mode().Perm() != mode || !info.ModTime().Equal(when) {
				t.Fatalf("folded=%t: %v %v %v, want %v %v", folded, info.Mode(), info.ModTime(), err, mode, when)
			}
		}
	}
	if err := os.Mkdir(filepath.Join(m.sessions, "12"), 0o750); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(filepath.Join(m.sessions, "12")); err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("new folder: %v %v", info, err)
	}
	if directory, err := os.Open(m.sessions); err != nil {
		t.Fatal(err)
	} else if err := errors.Join(directory.Sync(), directory.Close()); err != nil {
		t.Fatalf("sync a folder: %v", err)
	}
	if err := os.Remove(filepath.Join(m.sessions, "12")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(m.sessions); !errors.Is(err, syscall.ENOTEMPTY) {
		t.Fatalf("delete a full folder: %v", err)
	}
	if err := os.Symlink("a.jsonl", filepath.Join(m.sessions, "l")); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Link(path, filepath.Join(m.sessions, "l")); !errors.Is(err, syscall.EPERM) {
		t.Fatalf("link: %v", err)
	}
	if err := os.Symlink("a.jsonl", filepath.Join(m.native, "sessions", "2026", "link.jsonl")); err != nil {
		t.Fatal(err)
	}
	wantContent(t, filepath.Join(m.sessions, "link.jsonl"), "content\n")
}

var mappedContent = bytes.Repeat([]byte("0123456789abcdef"), 1024)

func TestMountMapsFilesIntoMemory(t *testing.T) {
	m := mountCanonical(t)
	path := filepath.Join(m.sessions, "a.jsonl")
	content := bytes.Clone(mappedContent)
	write(t, path, string(content))
	m.fold(t, "a", "/sessions/2026/a.jsonl")
	otherProgram(t, "map", path)()
	copy(content[5000:], "CHANGED")
	wantContent(t, path, string(content))
}

// otherProgram does something with a file in a process of its own, as everyone
// who uses the mount is one. It returns when the program has the file open;
// finish tells it to go on and waits for its end.
//
// Two things must never happen in the process that is also the mount, because
// Go does not know that the thread waits, and may stop the ones that would
// answer it: reading a file of the mount as memory, and starting a program
// while a file of the mount is open. The new program closes its copy first.
// Many threads that wait for the mount at once do not stop it for good, but
// now and then for a minute.
func otherProgram(t *testing.T, what, path string) (finish func()) {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMountOtherProgram$", "-test.timeout=1m")
	command.Env = append(os.Environ(), "CODEXFOLD_TEST_PROGRAM="+what, "CODEXFOLD_TEST_PATH="+path)
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	finish = sync.OnceFunc(func() {
		_ = input.Close()
		rest, _ := io.ReadAll(output)
		if err := command.Wait(); err != nil {
			t.Errorf("the other program: %v\n%s", err, rest)
		}
	})
	started := make([]byte, len("open\n"))
	if _, err := io.ReadFull(output, started); err != nil || string(started) != "open\n" {
		finish()
		t.Fatalf("the other program says %q: %v", started, err)
	}
	return finish
}

func TestMountOtherProgram(t *testing.T) {
	what := os.Getenv("CODEXFOLD_TEST_PROGRAM")
	if what == "" {
		t.Skip("helper process")
	}
	path := os.Getenv("CODEXFOLD_TEST_PATH")
	if what == "look up" {
		lookUpUntilTold(t, filepath.Join(path, "target.jsonl"), filepath.Join(path, "source.jsonl"))
		return
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	fmt.Println("open")
	if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
		t.Fatal(err)
	}
	if what != "map" {
		return
	}
	memory, err := unix.Mmap(int(file.Fd()), 0, len(mappedContent), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(memory, mappedContent) {
		t.Fatal("mapped content differs")
	}
	copy(memory[5000:], "CHANGED")
	if err := errors.Join(unix.Msync(memory, unix.MS_SYNC), unix.Munmap(memory)); err != nil {
		t.Fatal(err)
	}
}

func lookUpUntilTold(t *testing.T, paths ...string) {
	done := make(chan struct{})
	var lookups sync.WaitGroup
	for range 4 {
		lookups.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				for _, path := range paths {
					if _, err := os.Stat(path); err != nil && !errors.Is(err, os.ErrNotExist) {
						t.Errorf("look up %s: %v", filepath.Base(path), err)
					}
				}
			}
		})
	}
	fmt.Println("open")
	_, err := io.Copy(io.Discard, os.Stdin)
	close(done)
	lookups.Wait()
	if err != nil {
		t.Fatal(err)
	}
}

func TestMountEndsWhileAFileIsOpen(t *testing.T) {
	m := mountCanonical(t)
	path := filepath.Join(m.sessions, "a.jsonl")
	write(t, path, "content\n")
	closeFile := otherProgram(t, "hold", path)
	defer closeFile()
	started := time.Now()
	m.stop()
	if took := time.Since(started); took > 5*time.Second {
		t.Fatalf("stopping took %s", took)
	}
	closeFile()
	if err := os.WriteFile(filepath.Join(m.mount, "lost"), nil, 0o600); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("the folder under the mount takes files: %v", err)
	}
	defer startRealFuse3Mount(t, m.mount, m.filesystem)()
	wantContent(t, path, "content\n")
}

func TestMountReportsThatSomeoneElseRemovedIt(t *testing.T) {
	requireRealFuse3(t)
	mount := filepath.Join(t.TempDir(), "mount")
	ready, ended := make(chan struct{}), make(chan error, 1)
	go func() {
		ended <- Mount(context.Background(), HostOptions{MountPoint: mount, Filesystem: New(), Ready: func() { close(ready) }})
	}()
	select {
	case <-ready:
	case err := <-ended:
		t.Fatal(err)
	}
	if err := probeRealFuse3Mount(mount); err != nil {
		t.Fatalf("ready without its proof: %v", err)
	}
	if output, err := exec.Command("fusermount3", "-u", "-z", mount).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	if err := <-ended; err == nil {
		t.Fatal("nobody would start the service again")
	}
}

// TestMountActsLikeAnOrdinaryFolder does the same random things in the mount
// and in an ordinary folder and wants the same answer every time, while files
// are folded in between. Several do so at once, each with its own files.
func TestMountActsLikeAnOrdinaryFolder(t *testing.T) {
	seed := time.Now().UnixNano()
	if fixed, err := strconv.ParseInt(os.Getenv("CODEXFOLD_TEST_SEED"), 10, 64); err == nil {
		seed = fixed
	}
	t.Logf("CODEXFOLD_TEST_SEED=%d", seed)
	m := mountCanonical(t)
	t.Run("at once", func(t *testing.T) {
		for worker := range int64(6) {
			t.Run(fmt.Sprint(worker), func(t *testing.T) {
				t.Parallel()
				actLikeAnOrdinaryFolder(t, m, fmt.Sprint(worker), rand.New(rand.NewSource(seed+worker)))
			})
		}
	})
}

func actLikeAnOrdinaryFolder(t *testing.T, m mountedCanonical, worker string, random *rand.Rand) {
	steps := 2000
	plain := t.TempDir()
	folders := []string{"sessions/2026/" + worker, "archived_sessions/" + worker}
	var names []string
	for _, folder := range folders {
		for _, root := range []string{plain, m.mount} {
			if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		for _, name := range []string{"a", "b", "c", "d"} {
			names = append(names, folder+"/"+name+".jsonl")
		}
	}
	type pair struct {
		name  string
		flags int
		files [2]*os.File
	}
	var open []*pair
	roots := [2]string{plain, m.mount}
	pick := func() string { return names[random.Intn(len(names))] }
	folds, history := 0, []string(nil)
	// both does one thing in each folder and compares what comes back.
	both := func(what string, do func(side int) (any, error)) {
		history = append(history, what)
		var values [2]any
		var errs [2]error
		for side := range 2 {
			values[side], errs[side] = do(side)
		}
		var errnos [2]syscall.Errno
		for side, err := range errs {
			if err != nil && !errors.As(err, &errnos[side]) {
				t.Fatalf("%s: %v", what, err)
			}
		}
		if errnos[0] != errnos[1] || fmt.Sprint(values[0]) != fmt.Sprint(values[1]) {
			t.Fatalf("%s\nordinary folder: %.200v (%v)\nmount:           %.200v (%v)\nbefore: %q", what, values[0], errs[0], values[1], errs[1], history[max(0, len(history)-25):])
		}
	}
	about := func(info os.FileInfo, err error) (any, error) {
		if err != nil {
			return nil, err
		}
		stat := inode(t, info)
		return fmt.Sprint(info.Mode(), info.Size(), stat.Nlink, stat.Uid, stat.Gid), nil
	}
	data := make([]byte, 64<<10)
	for step := range steps {
		random.Read(data[:16])
		for index := 16; index < len(data); index += 16 {
			copy(data[index:], data[:16])
		}
		some := data[:1+random.Intn([]int{16, 5000, len(data)}[random.Intn(3)])]
		var file *pair
		if len(open) != 0 {
			file = open[random.Intn(len(open))]
		}
		switch action := random.Intn(20); {
		case action < 4 && len(open) < 6:
			flags := []int{os.O_RDONLY, os.O_WRONLY, os.O_RDWR}[random.Intn(3)]
			for _, extra := range []int{os.O_APPEND, os.O_CREATE, os.O_CREATE, os.O_EXCL, os.O_TRUNC} {
				if random.Intn(3) == 0 {
					flags |= extra
				}
			}
			if flags&os.O_CREATE == 0 {
				flags &^= os.O_EXCL
			}
			next := &pair{name: pick(), flags: flags}
			both(fmt.Sprintf("open %s %#x", next.name, flags), func(side int) (any, error) {
				var err error
				next.files[side], err = os.OpenFile(filepath.Join(roots[side], next.name), flags, 0o600)
				if err == nil {
					// Also after a failure: see otherProgram.
					t.Cleanup(func() { _ = next.files[side].Close() })
				}
				return nil, err
			})
			if next.files[0] != nil {
				open = append(open, next)
			}
		case action < 6 && file != nil:
			both("close "+file.name, func(side int) (any, error) { return nil, file.files[side].Close() })
			open = slices.DeleteFunc(open, func(other *pair) bool { return other == file })
		case action < 10 && file != nil:
			if file.flags&os.O_APPEND != 0 {
				both(fmt.Sprintf("append %d to %s", len(some), file.name), func(side int) (any, error) { return file.files[side].Write(some) })
				break
			}
			offset := int64(random.Intn(1 << 16))
			both(fmt.Sprintf("write %d at %d to %s", len(some), offset, file.name), func(side int) (any, error) { return file.files[side].WriteAt(some, offset) })
		case action < 13 && file != nil:
			offset, length := int64(random.Intn(1<<17)), random.Intn(1<<16)
			both(fmt.Sprintf("read %d at %d from %s", length, offset, file.name), func(side int) (any, error) {
				got := make([]byte, length)
				n, err := unix.Pread(int(file.files[side].Fd()), got, offset)
				return digest(got[:max(n, 0)], err)
			})
		case action == 13 && file != nil:
			size := int64(random.Intn(1 << 17))
			both(fmt.Sprintf("truncate open %s to %d", file.name, size), func(side int) (any, error) { return nil, file.files[side].Truncate(size) })
		case action == 14 && file != nil:
			both("stat open "+file.name, func(side int) (any, error) { return about(file.files[side].Stat()) })
		case action == 15:
			name := pick()
			both("delete "+name, func(side int) (any, error) { return nil, os.Remove(filepath.Join(roots[side], name)) })
		case action == 16:
			from, to := pick(), pick()
			flags := uint(random.Intn(2)) * unix.RENAME_NOREPLACE
			both(fmt.Sprintf("rename %s to %s %d", from, to, flags), func(side int) (any, error) {
				return nil, unix.Renameat2(unix.AT_FDCWD, filepath.Join(roots[side], from), unix.AT_FDCWD, filepath.Join(roots[side], to), flags)
			})
		case action == 17:
			name, mode := pick(), []os.FileMode{0o600, 0o640}[random.Intn(2)]
			both(fmt.Sprintf("chmod %s %o", name, mode), func(side int) (any, error) {
				return nil, os.Chmod(filepath.Join(roots[side], name), mode)
			})
		case action == 18:
			name := pick()
			if _, _, errno := m.filesystem.sessionForPath("/" + name); errno == syscall.ENOENT {
				if info, err := os.Stat(filepath.Join(m.mount, name)); err == nil && info.Size() != 0 {
					// A file that is open stays as it is.
					if m.tryFold(t, fmt.Sprintf("s%s-%d", worker, step), "/"+name, 20*time.Millisecond) == nil {
						folds++
						history = append(history, "fold "+name)
					}
				}
			}
		}
		if step%50 == 0 {
			for _, name := range names {
				both("stat "+name, func(side int) (any, error) { return about(os.Stat(filepath.Join(roots[side], name))) })
				both("content of "+name, func(side int) (any, error) { return digest(os.ReadFile(filepath.Join(roots[side], name))) })
			}
			for _, folder := range folders {
				both("list "+folder, func(side int) (any, error) {
					entries, err := os.ReadDir(filepath.Join(roots[side], folder))
					return entries, err
				})
			}
		}
	}
	for _, file := range open {
		both("close "+file.name, func(side int) (any, error) { return nil, file.files[side].Close() })
	}
	t.Logf("%d steps, %d folds", steps, folds)
}

func digest(content []byte, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	return fmt.Sprintf("%d bytes %x", len(content), sha256.Sum256(content)), nil
}

// The service never goes through its own mount; see mountid.Own.
func TestMountAnswersItsOwnProcessWithoutTheKernel(t *testing.T) {
	requireRealFuse3(t)
	root := t.TempDir()
	mount, native := filepath.Join(root, "mount"), filepath.Join(root, "native")
	if err := errors.Join(os.Mkdir(mount, 0o700), os.MkdirAll(filepath.Join(native, "sessions"), 0o700)); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(native, "sessions", "a.jsonl"), "content\n")
	filesystem := NewCanonical()
	filesystem.SetNativeRoot(native)
	ready, done := make(chan struct{}), make(chan error, 1)
	go func() {
		done <- Mount(t.Context(), HostOptions{MountPoint: mount, Filesystem: filesystem, Foreground: true, Ready: func() { close(ready) }})
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	path := filepath.Join(mount, "sessions", "a.jsonl")
	seen, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	// Taken away while a file is open, the mount still answers, but no path
	// leads to it any more.
	closeFile := otherProgram(t, "hold", path)
	defer func() {
		closeFile()
		<-done
	}()
	if err := unmount(mount); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the path still leads somewhere: %v", err)
	}
	identity, err := mountid.Read(mount)
	if err := errors.Join(err, mountid.Validate(identity)); err != nil {
		t.Fatal(err)
	}
	info, err := mountid.Files()(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != seen.Size() || !info.ModTime().Equal(seen.ModTime()) || info.Mode() != seen.Mode() {
		t.Fatalf("%v for itself, %v for others", info, seen)
	}
}

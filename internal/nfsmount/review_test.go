//go:build !windows

package nfsmount

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"
)

// smallDisk gives a folder on a disk of 64 KiB.
func smallDisk(t *testing.T) string {
	disk := os.Getenv("REVIEW_SMALL_DISK")
	if disk == "" {
		t.Skip("needs a small disk")
	}
	folder, err := os.MkdirTemp(disk, "n")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	return folder
}

func fill(t *testing.T, folder string) (free func()) {
	path := filepath.Join(folder, "full")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	for err == nil {
		_, err = file.Write(make([]byte, 512))
	}
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	_ = file.Close()
	return func() { _ = os.Remove(path) }
}

func startOn(t *testing.T, folder string) *mounted {
	m := start(t)
	m.stop()
	m.options.NamesPath = filepath.Join(folder, "names")
	m.run(t)
	return m
}

// 1. Files made on a full disk, a restart, and other files.
func TestReviewNumbersGivenOnAFullDisk(t *testing.T) {
	folder := smallDisk(t)
	m := startOn(t, folder)
	free := fill(t, folder)
	sessions := m.sessions()
	type made struct {
		handle  []byte
		content string
	}
	var before []made
	for n := range 300 {
		name := fmt.Sprintf("before-%03d.jsonl", n)
		handle, status := m.create(sessions, name, createNew, 0)
		if status != 0 {
			t.Fatalf("create: %d", status)
		}
		if _, status := m.write(handle, 0, []byte(name), 2); status != 0 {
			t.Fatalf("write: %d", status)
		}
		before = append(before, made{handle, name})
	}
	m.stop()
	free()
	m.run(t)
	sessions = m.sessions()
	for n := range 300 {
		name := fmt.Sprintf("after--%03d.jsonl", n)
		handle, status := m.create(sessions, name, createNew, 0)
		if status != 0 {
			t.Fatalf("create: %d", status)
		}
		m.write(handle, 0, []byte(name), 2)
	}
	right, gone, wrong, example := 0, 0, 0, ""
	for _, file := range before {
		switch data, status := m.read(file.handle, 0, 100); {
		case status != 0:
			gone++
		case string(data) == file.content:
			right++
		default:
			wrong++
			example = fmt.Sprintf("%s reads as %s", file.content, data)
		}
	}
	t.Logf("%d right, %d gone", right, gone)
	if wrong != 0 {
		t.Errorf("%d of %d handles lead to another file, such as %s", wrong, len(before), example)
	}
	m.stop()
}

// 2. An open file is renamed on a full disk and another one takes its name.
func TestReviewARenameOnAFullDisk(t *testing.T) {
	folder := smallDisk(t)
	m := startOn(t, folder)
	sessions := m.sessions()
	open, _ := m.create(sessions, "log", createNew, 0)
	m.write(open, 0, []byte("the open file"), 2)
	free := fill(t, folder)
	for n := range 300 { // what was left of the last block
		m.create(sessions, fmt.Sprintf("other-%d", n), createNew, 0)
	}
	if status := m.rename(sessions, "log", sessions, "log.old"); status != 0 {
		t.Fatalf("rename: %d", status)
	}
	other, _ := m.create(sessions, "log", createNew, 0)
	m.write(other, 0, []byte("another file!"), 2)
	m.stop()
	free()
	m.run(t)
	data, status := m.read(open, 0, 100)
	t.Logf("status %d, %q", status, data)
	if status == 0 && string(data) != "the open file" {
		t.Errorf("the open file reads as %q", data)
	}
	if _, status := m.write(open, 0, []byte("WRITTEN"), 2); status == 0 {
		if data, _ := os.ReadFile(filepath.Join(m.native, "sessions", "log")); string(data) != "another file!" {
			t.Errorf("a write to the open file went to the other one: %q", data)
		}
	}
	m.stop()
}

// 3. The service starts while the disk is full.
func TestReviewStartOnAFullDisk(t *testing.T) {
	folder := smallDisk(t)
	m := startOn(t, folder)
	sessions := m.sessions()
	handle, _ := m.create(sessions, "a", createNew, 0)
	m.write(handle, 0, []byte("content"), 2)
	m.stop()
	defer fill(t, folder)()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	names, err := openNames(m.options.NamesPath)
	if err != nil {
		t.Errorf("the service does not start: %v", err)
	} else {
		_ = names.close()
	}
	<-ctx.Done()
}

// unfolding replaces a file when it is opened for writing, as a folded .zst is.
// The first reader opens it before, and gets its answer after.
type unfolding struct {
	Files
	path   string
	once   *sync.Once
	opened chan struct{}
	goOn   chan struct{}
}

func (u unfolding) Open(name string, flags int) (uint64, syscall.Errno) {
	if flags&(os.O_WRONLY|os.O_RDWR) != 0 {
		data, err := os.ReadFile(u.path)
		if err == nil {
			err = os.WriteFile(u.path+".new", data, 0o600)
		}
		if err == nil {
			err = os.Rename(u.path+".new", u.path)
		}
		if err != nil {
			return 0, syscall.EIO
		}
		return u.Files.Open(name, flags)
	}
	handle, errno := u.Files.Open(name, flags)
	u.once.Do(func() { close(u.opened); <-u.goOn })
	return handle, errno
}

// 4. A reader opens the file, a writer replaces it, and the reader is kept.
func TestReviewAReaderFromBeforeTheWriter(t *testing.T) {
	m := start(t)
	m.stop()
	path := filepath.Join(m.native, "sessions", "f.zst")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	u := unfolding{path: path, once: new(sync.Once), opened: make(chan struct{}), goOn: make(chan struct{})}
	m.around = func(files Files) Files { u.Files = files; return u }
	m.run(t)
	file, _, _ := m.lookup(m.sessions(), "f.zst")
	reader := &client{t: t, connection: dial(t, m.options.SocketPath)}
	done := make(chan struct{})
	go func() { reader.read(file, 0, 10); close(done) }()
	<-u.opened
	if _, status := m.write(file, 0, []byte("new"), 2); status != 0 {
		t.Fatal(status)
	}
	close(u.goOn)
	<-done
	if data, _ := m.read(file, 0, 10); string(data) != "new" {
		t.Errorf("after a confirmed write of %q the file reads as %q", "new", data)
	}
	m.stop()
}

// 5. Both names of a rename are the same file already.
func TestReviewARenameToItsOtherName(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	file, _ := m.create(sessions, "a", createNew, 0)
	m.write(file, 0, []byte("content"), 2)
	if status := m.link(file, sessions, "b"); status != 0 {
		t.Fatalf("link: %d", status)
	}
	other, _, _ := m.lookup(sessions, "b")
	t.Logf("rename: %d", m.rename(sessions, "a", sessions, "b"))
	for _, name := range []string{"a", "b"} {
		_, _, status := m.lookup(sessions, name)
		t.Logf("%s: %d", name, status)
	}
	if _, status := m.read(other, 0, 10); status != 0 {
		t.Errorf("the handle of b does not work any more: %d", status)
	}
	m.stop()
}

// 6. Two programs delete the same file.
func TestReviewTheSecondDeletion(t *testing.T) {
	before := repeatsEnd
	defer func() { repeatsEnd = before }()
	repeatsEnd = 0
	m := start(t)
	sessions := m.sessions()
	m.create(sessions, "a", createNew, 0)
	t.Logf("first: %d, second: %d", m.remove(12, sessions, "a"), m.remove(12, sessions, "a"))
	m.stop()
}

// slow lets one write wait.
type slow struct {
	Files
	once    *sync.Once
	waiting chan struct{}
	goOn    chan struct{}
}

func (s slow) Write(handle uint64, data []byte, offset int64) (int, syscall.Errno) {
	s.once.Do(func() { close(s.waiting); <-s.goOn })
	return s.Files.Write(handle, data, offset)
}

// 7. A request of a connection that is gone is done after the ones of the next.
func TestReviewARequestOfTheLastConnection(t *testing.T) {
	m := start(t)
	m.stop()
	s := slow{once: new(sync.Once), waiting: make(chan struct{}), goOn: make(chan struct{})}
	m.around = func(files Files) Files { s.Files = files; return s }
	m.run(t)
	file, _ := m.create(m.sessions(), "f", createNew, 0)
	request := &encoder{data: make([]byte, 4)}
	for _, value := range []uint32{1000, 0, 2, programNFS, version3, 7, 1, 0, 0, 0} {
		request.uint32(value)
	}
	request.opaque(file)
	request.uint64(0)
	request.uint32(3)
	request.uint32(2)
	request.opaque([]byte("one"))
	size := len(request.data) - 4
	request.data[0], request.data[1], request.data[2], request.data[3] = 0x80, byte(size>>16), byte(size>>8), byte(size)
	if _, err := m.connection.Write(request.data); err != nil {
		t.Fatal(err)
	}
	<-s.waiting
	_ = m.connection.Close()
	next := &client{t: t, connection: dial(t, m.options.SocketPath)}
	done := make(chan struct{})
	go func() {
		next.write(file, 0, []byte("one"), 2) // once more
		next.write(file, 0, []byte("two"), 2)
		close(done)
	}()
	select {
	case <-done:
		t.Log("the next connection did not wait")
	case <-time.After(time.Second):
		t.Log("the next connection waits")
	}
	close(s.goOn)
	<-done
	time.Sleep(200 * time.Millisecond)
	if data, _ := os.ReadFile(filepath.Join(m.native, "sessions", "f")); string(data) != "two" {
		t.Errorf("the file has %q", data)
	}
	m.stop()
}

// 8. Killed after the rename and before the table says so. macOS asks again.
func TestReviewKilledAfterARename(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	open, _ := m.create(sessions, "a", createNew, 0)
	m.write(open, 0, []byte("content"), 2)
	m.stop()
	if err := os.Rename(filepath.Join(m.native, "sessions", "a"), filepath.Join(m.native, "sessions", "b")); err != nil {
		t.Fatal(err)
	}
	m.run(t)
	sessions = m.sessions()
	t.Logf("once more: %d", m.rename(sessions, "a", sessions, "b"))
	if _, status := m.read(open, 0, 10); status != 0 {
		t.Errorf("the open file does not work any more: %d", status)
	}
	m.stop()
}

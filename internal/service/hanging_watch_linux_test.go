package service

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/jstar0/codexfold/internal/mountid"
)

// stuckRoot is a mount with one file, which never answers for any other name.
// That is what a service looks like that works and waits for itself.
type stuckRoot struct{ fs.Inode }

func (r *stuckRoot) Lookup(ctx context.Context, name string, out *fuse.EntryOut) (*fs.Inode, syscall.Errno) {
	if name != "open" {
		select {}
	}
	return r.NewInode(ctx, &fs.MemRegularFile{Data: []byte("made up"), Attr: fuse.Attr{Mode: 0o400}}, fs.StableAttr{}), 0
}

var _ fs.NodeLookuper = (*stuckRoot)(nil)

func TestHelperServiceWithAStuckMount(t *testing.T) {
	folder := os.Getenv("CODEXFOLD_TEST_STUCK_MOUNT")
	if folder == "" {
		t.Skip("only a helper")
	}
	if _, err := AcquireProcessLock(filepath.Join(folder, "service.lock")); err != nil {
		t.Fatal(err)
	}
	server, err := fs.Mount(filepath.Join(folder, "mount"), &stuckRoot{}, &fs.Options{MountOptions: fuse.MountOptions{FsName: "codexfold", Name: "codexfold"}})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("mounted")
	server.Wait()
}

func TestAServiceWhoseMountIsStuckIsEnded(t *testing.T) {
	if os.Getenv("CODEXFOLD_RUN_FUSE3_TEST") != "1" {
		t.Skip("set CODEXFOLD_RUN_FUSE3_TEST=1 to mount")
	}
	t.Run("no file is open", func(t *testing.T) { endStuckService(t, false, 1800*time.Millisecond, 5*time.Second) })
	t.Run("a file is open", func(t *testing.T) { endStuckService(t, true, 6*time.Second, 12*time.Second) })
}

func endStuckService(t *testing.T, open bool, atLeast, atMost time.Duration) {
	folder := t.TempDir()
	mount := filepath.Join(folder, "mount")
	if err := os.Mkdir(mount, 0o700); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=^TestHelperServiceWithAStuckMount$")
	command.Env = append(os.Environ(), "CODEXFOLD_TEST_STUCK_MOUNT="+folder)
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	t.Cleanup(func() {
		_ = command.Process.Kill()
		<-ended
		_ = exec.Command("fusermount3", "-uz", mount).Run()
	})
	_, readErr := io.ReadFull(output, make([]byte, len("mounted")))
	go func() {
		_ = command.Wait()
		close(ended)
	}()
	if readErr != nil {
		t.Fatal(readErr)
	}
	us := ""
	if open {
		file, err := os.Open(filepath.Join(mount, "open"))
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		us = fmt.Sprintf("(process %d)", os.Getpid())
	}
	pid := command.Process.Pid
	ctx, cancel := context.WithCancel(t.Context())
	events := make(chan string, 100)
	watch := &HangingWatch{
		Limit:       1800 * time.Millisecond,
		Mounted:     func() (bool, error) { return MountPresent(mount) },
		Ask:         func() (<-chan bool, func(), error) { return mountid.AskService(mount) },
		Transferred: func() (uint64, bool) { return ProcessTransferred(pid) },
		Processor:   func() time.Duration { return ProcessorTime(pid) },
		OpenFile:    func() (string, error) { return OpenFileInMount(mount) },
		End:         func() error { return EndHanging(filepath.Join(folder, "service.lock"), pid) },
		RecordPath:  filepath.Join(folder, "service-hangs.json"),
		Event:       func(text string) { events <- text },
	}
	done := make(chan struct{})
	begun := time.Now()
	go func() {
		watch.Run(ctx)
		close(done)
	}()
	select {
	case <-ended:
	case <-time.After(atMost):
		t.Error("it still runs")
	}
	if took := time.Since(begun); took < atLeast {
		t.Errorf("it was ended after %s", took)
	}
	cancel()
	<-done
	close(events)
	// The next service finds the mount, which answers that nobody is there.
	answered, _, err := mountid.AskService(mount)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case served := <-answered:
		if served {
			t.Error("the mount of a service that is gone counts as served")
		}
	case <-time.After(10 * time.Second):
		t.Error("the mount of a service that is gone does not answer")
	}
	last := ""
	for last = range events {
		t.Log(last)
	}
	if !strings.Contains(last, "is ended") || !strings.Contains(last, us) {
		t.Errorf("said last: %q", last)
	}
}

// Go wakes its own threads with eight bytes. A service that waits does that all
// the time, and the more often the busier the computer is.
func TestThreadsThatWakeEachOtherAreNoWork(t *testing.T) {
	out, in, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	defer in.Close()
	transferred := func() uint64 {
		bytes, known := ProcessTransferred(os.Getpid())
		if !known {
			t.Skip("the system does not say")
		}
		return bytes
	}
	const often = 20_000
	before := transferred()
	for range often {
		if _, err := in.Write(make([]byte, wakeBytes)); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Read(make([]byte, wakeBytes)); err != nil {
			t.Fatal(err)
		}
	}
	waited := transferred()
	// Looking itself reads a little.
	if waited-before > often/4 {
		t.Errorf("waking %d times counts as %d bytes", often, waited-before)
	}
	if err := os.WriteFile(filepath.Join(t.TempDir(), "work"), make([]byte, 10*often), 0o600); err != nil {
		t.Fatal(err)
	}
	if worked := transferred() - waited; worked < 9*often {
		t.Errorf("writing %d bytes counts as %d", 10*often, worked)
	}
}

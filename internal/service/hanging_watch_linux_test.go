package service

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func TestAServiceThatWorksAndDoesNotAnswerIsEndedWhenNoFileIsOpen(t *testing.T) {
	if os.Getenv("CODEXFOLD_RUN_FUSE3_TEST") != "1" {
		t.Skip("set CODEXFOLD_RUN_FUSE3_TEST=1 to mount")
	}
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
	file, err := os.Open(filepath.Join(mount, "open"))
	if err != nil {
		t.Fatal(err)
	}
	pid := command.Process.Pid
	ctx, cancel := context.WithCancel(t.Context())
	watch := &HangingWatch{
		Limit:      1800 * time.Millisecond,
		Mounted:    func() (bool, error) { return MountPresent(mount) },
		Ask:        func() (<-chan struct{}, func(), error) { return mountid.Ask(mount) },
		Progress:   func() string { return ProcessProgress(pid) },
		OpenFile:   func() (string, error) { return OpenFileInMount(mount) },
		End:        func() error { return EndHanging(filepath.Join(folder, "service.lock"), pid) },
		RecordPath: filepath.Join(folder, "service-hangs.json"),
		Event:      func(text string) { t.Log(text) },
	}
	done := make(chan struct{})
	go func() {
		watch.Run(ctx)
		close(done)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-ended:
		t.Fatal("it was ended while a file was open")
	case <-time.After(6 * time.Second):
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("it still runs")
	}
}

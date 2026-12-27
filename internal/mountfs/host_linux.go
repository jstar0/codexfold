package mountfs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/hanwen/go-fuse/v2/fs"
	"github.com/hanwen/go-fuse/v2/fuse"

	"github.com/jstar0/codexfold/internal/buildid"
	"github.com/jstar0/codexfold/internal/mountid"
)

// Available reports whether this program can mount. What the machine must have
// for it, /dev/fuse and fusermount3, is only known when a mount starts.
func Available() bool { return true }

// remember is how long the kernel relies on a name and its attributes. It knows
// of everything that is done through the mount, and folding changes nothing it
// could see. Only a change made past the mount can be unknown to it, and only
// this long. It would otherwise ask again for every folder of every path. Names
// that do not exist are never remembered.
var remember = time.Second

// mountHost speaks the kernel's FUSE protocol itself and needs no library on
// the machine. fusermount3 is the one program that may mount for a user.
func mountHost(ctx context.Context, options HostOptions) error {
	if _, err := fusermount(); err != nil {
		return err
	}
	build := options.BuildSHA256
	if build == "" {
		var err error
		if build, err = buildid.CurrentSHA256(); err != nil {
			return fmt.Errorf("hash mounted executable: %w", err)
		}
	}
	identity, err := mountid.New(build)
	if err != nil {
		return fmt.Errorf("generate mount identity: %w", err)
	}
	statRoot := options.StorageRoot
	if statRoot == "" {
		statRoot = filepath.Dir(options.MountPoint)
	}

	var ready atomic.Bool
	end, err := mountid.Serve(mountid.Own{
		MountPoint: options.MountPoint,
		Identity: func() ([]byte, error) {
			if !ready.Load() {
				return nil, os.ErrNotExist
			}
			return []byte(identity), nil
		},
		Lstat: func(relative string) (os.FileInfo, error) {
			if !ready.Load() {
				return nil, os.ErrNotExist
			}
			return ownLstat(options.Filesystem, path.Join("/", relative))
		},
	})
	if err != nil {
		return err
	}
	defer end()

	// The folder under the mount is read-only whenever nothing is mounted, so
	// that Codex gets an error instead of writing where no one will look. Only
	// fusermount3 needs it writable, for a moment. This descriptor still
	// reaches it when the mount covers it.
	below, err := os.Open(options.MountPoint)
	if err != nil {
		return err
	}
	defer below.Close()
	if err := below.Chmod(0o700); err != nil {
		return err
	}
	view := &kernelView{core: options.Filesystem, statRoot: statRoot, activity: options.Activity, recorder: options.OperationRecorder, numbers: map[uint64]*kernelNode{}}
	root := &kernelNode{view: view}
	timeout := remember
	mountOptions := &fs.Options{
		EntryTimeout:    &timeout,
		AttrTimeout:     &timeout,
		NullPermissions: true,
		RootStableAttr:  &fs.StableAttr{Ino: 2},
		MountOptions: fuse.MountOptions{
			FsName: "codexfold",
			Name:   "codexfold",
			// The kernel checks the permissions we report.
			Options:              []string{"default_permissions"},
			IgnoreSecurityLabels: true,
		},
	}
	names := &steadyNames{RawFileSystem: fs.NewNodeFS(root, mountOptions)}
	server, mountErr := fuse.NewServer(names, options.MountPoint, &mountOptions.MountOptions)
	if mountErr == nil {
		go server.Serve()
		mountErr = server.WaitMount()
	}
	sealErr := below.Chmod(0o500)
	if mountErr != nil {
		return errors.Join(fmt.Errorf("mount: %w", mountErr), sealErr)
	}
	ended := make(chan struct{})
	go func() {
		server.Wait()
		close(ended)
	}()
	stop := func() error { return detach(options.MountPoint, ended) }
	if sealErr != nil {
		return errors.Join(fmt.Errorf("seal the folder under the mount: %w", sealErr), stop())
	}
	if hidden, _ := below.Readdirnames(1); len(hidden) != 0 {
		return errors.Join(fmt.Errorf("something wrote %q under the mount while it started", hidden[0]), stop())
	}

	// This file proves to everyone that the mount is ours and complete.
	health := &fs.MemRegularFile{Data: []byte(identity), Attr: fuse.Attr{
		Mode: 0o400, Nlink: 1, Owner: fuse.Owner{Uid: uint32(os.Getuid()), Gid: uint32(os.Getgid())},
	}}
	root.AddChild(mountid.Path, root.NewPersistentInode(ctx, health, fs.StableAttr{Ino: 3}), true)
	ready.Store(true)
	if options.Ready != nil {
		options.Ready()
	}
	select {
	case <-ctx.Done():
		return stop()
	case <-ended:
		return errors.New("the mount was removed while the service was running")
	}
}

// detach takes the mount away at once, also while programs have files open in
// it, and then gives them a moment to finish.
func detach(mountPoint string, ended <-chan struct{}) error {
	mount, _ := findMount(mountPoint)
	if err := unmount(mountPoint); err != nil {
		return err
	}
	select {
	case <-ended:
		return nil
	case <-time.After(time.Second):
	}
	// Someone still has a file open. The kernel now answers for us, as it
	// would if this process ended.
	if _, connection, known := strings.Cut(mount.device, ":"); known {
		if os.WriteFile("/sys/fs/fuse/connections/"+connection+"/abort", []byte("1"), 0) == nil {
			<-ended
		}
	}
	return nil
}

func fusermount() (string, error) {
	for _, name := range []string{"fusermount3", "fusermount"} {
		if program, err := exec.LookPath(name); err == nil {
			return program, nil
		}
	}
	return "", errors.New("fusermount3 is missing: install the package fuse3")
}

func unmount(mountPoint string) error {
	program, err := fusermount()
	if err != nil {
		return err
	}
	if output, err := exec.Command(program, "-u", "-z", mountPoint).CombinedOutput(); err != nil {
		return fmt.Errorf("unmount %s: %w: %s", mountPoint, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// recoverStaleMount takes away what a crashed service left behind. Until then
// every access fails with "Transport endpoint is not connected", which is
// right: an empty folder would look like deleted sessions.
func recoverStaleMount(mountPoint string) error {
	for {
		mount, mounted := findMount(mountPoint)
		if !mounted {
			return nil
		}
		if !strings.HasPrefix(mount.filesystem, "fuse") || !strings.Contains(strings.ToLower(mount.source), "codexfold") {
			return fmt.Errorf("mount point is already used by %s source %s", mount.filesystem, mount.source)
		}
		_, err := os.ReadFile(filepath.Join(mountPoint, mountid.Path))
		if err == nil {
			return errors.New("a healthy CodexFold mount is already active")
		}
		if !errors.Is(err, syscall.ENOTCONN) && !errors.Is(err, syscall.ECONNABORTED) && !errors.Is(err, syscall.EIO) {
			return fmt.Errorf("CodexFold mount is not proven stale: %w", err)
		}
		if err := unmount(mountPoint); err != nil {
			return err
		}
	}
}

type mountEntry struct{ device, filesystem, source string }

func findMount(mountPoint string) (mount mountEntry, mounted bool) {
	data, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return mount, false
	}
	want := filepath.Clean(mountPoint)
	for line := range strings.Lines(string(data)) {
		place, device, _ := strings.Cut(line, " - ")
		fields, about := strings.Fields(place), strings.Fields(device)
		if len(fields) >= 5 && len(about) >= 2 && filepath.Clean(unescapeMountField(fields[4])) == want {
			mount, mounted = mountEntry{fields[2], about[0], unescapeMountField(about[1])}, true // the last one is on top
		}
	}
	return mount, mounted
}

func unescapeMountField(value string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`).Replace(value)
}

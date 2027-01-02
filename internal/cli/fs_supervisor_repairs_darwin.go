package cli

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/launcher"
	"github.com/jstar0/codexfold/internal/service"
	"golang.org/x/sys/unix"
)

// backendStopWait leaves the backend time to finish what it is writing.
const backendStopWait = 10 * time.Second

var runFSKitOtherCopiesCommand = func(ctx context.Context, launcher string) ([]byte, error) {
	return exec.CommandContext(ctx, launcher, "--other-copies").Output()
}

type fsKitRepairs struct {
	resourcePath string
	fsKitType    string
	event        func(string)
	lookupSlot   chan struct{}
}

func newFSKitRepairs(resourcePath, fsKitType string, event func(string)) service.NativeFSKitRepairs {
	return &fsKitRepairs{resourcePath: resourcePath, fsKitType: fsKitType, event: event, lookupSlot: make(chan struct{}, 1)}
}

func (r *fsKitRepairs) MountReadOnly(ctx context.Context, folder string) error {
	return service.MountFSKitReadOnly(ctx, r.fsKitType, r.resourcePath, folder)
}

func (r *fsKitRepairs) MountSpare(ctx context.Context, mountPoint string) error {
	return service.MountSpare(ctx, r.resourcePath, mountPoint)
}

// installedFSKitApp is the App that launchd started this supervisor from. It
// is empty for a supervisor that was started in another way.
func installedFSKitApp(ctx context.Context) string {
	parent, err := strconv.Atoi(os.Getenv(launcher.ParentPIDEnvironment))
	if err != nil || parent <= 1 {
		return ""
	}
	executable, err := inspectFSKitProcessExecutable(ctx, parent)
	if err != nil {
		return ""
	}
	app, err := service.FSKitAppPathFromLauncher(executable)
	if err != nil {
		return ""
	}
	return app
}

func (r *fsKitRepairs) SelectExtension(ctx context.Context, again bool) error {
	app := installedFSKitApp(ctx)
	if app == "" {
		return nil
	}
	return selectFSKitExtension(ctx, app, again, r.event)
}

// selectFSKitExtension takes other copies of the App off the list that macOS
// picks an extension from: a build, a disk image or an older download. macOS
// may start any of them, and one that it cannot start keeps the mount away for
// good. The copies themselves stay as they are, and opening one of them puts it
// on the list again. The installed App is never taken off, because its approval
// could go with it.
func selectFSKitExtension(ctx context.Context, app string, again bool, event func(string)) error {
	host, err := service.FSKitHostLauncherPath(app)
	if err != nil {
		return err
	}
	output, listErr := runFSKitOtherCopiesCommand(ctx, host)
	installed, err := os.Stat(app)
	if err != nil {
		return err
	}
	var result []error
	if listErr != nil {
		result = append(result, fmt.Errorf("list the copies of the App: %w", listErr))
	}
	for copied := range strings.Lines(string(output)) {
		copied = strings.TrimSuffix(copied, "\n")
		if !filepath.IsAbs(copied) || filepath.Ext(copied) != ".app" {
			continue
		}
		if info, err := os.Stat(copied); err == nil && os.SameFile(info, installed) {
			continue
		}
		if err := unregisterFSKitAppRegistration(ctx, copied); err != nil {
			result = append(result, err)
		} else {
			event("macOS may no longer start the extension of this copy of the App: " + copied)
		}
	}
	if again {
		if output, err := runFSKitLaunchServicesCommand(ctx, "-f", "-R", "-trusted", app); err != nil {
			result = append(result, commandOutputError("register FSKit app", output, err))
		}
	}
	return errors.Join(result...)
}

// StopExtensions does nothing while a CodexFold mount is there, because it
// cannot tell which process serves that one.
func (*fsKitRepairs) StopExtensions(ctx context.Context) error {
	if mounts, err := countFSKitMounts(); err != nil || mounts != 0 {
		return err
	}
	return stopFSKitExtensions(ctx)
}

func stopFSKitExtensions(ctx context.Context) error {
	pids, err := listFSKitUserProcessIDs(ctx, codexFoldFSKitModuleProcessName)
	if err != nil {
		return err
	}
	for _, pid := range pids {
		err = errors.Join(err, stopProcess(ctx, pid, 2*time.Second))
	}
	return err
}

func countFSKitMounts() (int, error) {
	return service.WithinTime(5*time.Second, readFSKitMountCount)
}

func readFSKitMountCount() (int, error) {
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return 0, err
	}
	stats := make([]unix.Statfs_t, count+8)
	if count, err = unix.Getfsstat(stats, unix.MNT_NOWAIT); err != nil {
		return 0, err
	}
	mounts := 0
	for _, stat := range stats[:count] {
		if strings.EqualFold(unix.ByteSliceToString(stat.Fstypename[:]), "codexfold") {
			mounts++
		}
	}
	return mounts, nil
}

// Release leaves the mount while a program has a file open in it, because what
// was written last could be lost. Otherwise it asks macOS to unmount. That does
// not return while the extension hangs, and nobody can read the mount table any
// more, so the table is read first and the extension is ended afterwards.
func (*fsKitRepairs) Release(ctx context.Context, mountPoint string) error {
	open, err := openFileIn(ctx, mountPoint)
	if err != nil {
		return err
	}
	if open != "" {
		return errors.New("a program has a file open, and the mount stays until it is closed")
	}
	mounts, countErr := countFSKitMounts()
	if unmountNativeFSKitWithBudget(ctx, mountPoint, false, 15*time.Second) == nil {
		return nil
	}
	if countErr == nil && mounts == 1 {
		countErr = stopFSKitExtensions(ctx)
	}
	return errors.Join(countErr, unmountNativeFSKitWithBudget(ctx, mountPoint, true, 15*time.Second))
}

// openFileIn names one file below the folder that a program has open. It asks
// the kernel about the processes and never the mount, which may not answer. A
// program that only has its current folder there loses nothing.
func openFileIn(ctx context.Context, folder string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	output, err := service.RunWithoutWaiting(ctx, "/usr/sbin/lsof", "-nPbw", "-Ffn")
	// It ends with 1 when it may not look into every process.
	if exitErr := new(exec.ExitError); err != nil && (!errors.As(err, &exitErr) || ctx.Err() != nil || len(output) == 0) {
		return "", fmt.Errorf("look for open files: %w", err)
	}
	prefix, descriptor := "n"+filepath.Clean(folder)+"/", ""
	for line := range strings.Lines(string(output)) {
		if line[0] == 'f' {
			descriptor = strings.TrimSpace(line[1:])
		}
		if strings.HasPrefix(line, prefix) && descriptor != "cwd" && descriptor != "rtd" {
			return strings.TrimSuffix(line[1:], "\n"), nil
		}
	}
	return "", nil
}

// RestartBackend ends the process behind the socket, and launchd starts the
// next one. A crash at any time loses nothing, so this does not either. A
// backend that is still loading has no socket and goes on.
func (r *fsKitRepairs) RestartBackend(ctx context.Context) error {
	pid, err := fsKitBackendProcess(ctx, r.resourcePath)
	if err != nil {
		return err
	}
	return stopProcess(ctx, pid, backendStopWait)
}

func fsKitBackendProcess(ctx context.Context, resourcePath string) (int, error) {
	descriptorPath, err := fskitproto.ResourceDescriptorPath(resourcePath)
	if err != nil {
		return 0, err
	}
	data, err := os.ReadFile(descriptorPath)
	if err != nil {
		return 0, err
	}
	descriptor, err := fskitproto.DecodeDescriptor(data)
	if err != nil {
		return 0, err
	}
	// Asking over a connection does not work: a process that hangs soon has as
	// many of them waiting as macOS allows, and refuses the next.
	output, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "-t", "--", descriptor.SocketPath).Output()
	if err != nil {
		return 0, fmt.Errorf("find the process of the socket: %w", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(output)))
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return 0, fmt.Errorf("the socket does not belong to one other process: %q", output)
	}
	return pid, nil
}

func stopProcess(ctx context.Context, pid int, patience time.Duration) error {
	if err := signalFSKitProcess(pid, unix.SIGTERM); errors.Is(err, unix.ESRCH) {
		return nil
	} else if err != nil {
		return fmt.Errorf("stop process %d: %w", pid, err)
	}
	deadline := time.Now().Add(patience)
	for time.Now().Before(deadline) {
		if errors.Is(signalFSKitProcess(pid, 0), unix.ESRCH) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	if err := signalFSKitProcess(pid, unix.SIGKILL); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("end process %d: %w", pid, err)
	}
	return nil
}

func (r *fsKitRepairs) Lookup(ctx context.Context, mountPoint string) error {
	// The system call cannot be interrupted. One that never returns keeps its
	// place, so they do not pile up.
	select {
	case r.lookupSlot <- struct{}{}:
	default:
		return errors.New("the last lookup has not returned")
	}
	result := make(chan error, 1)
	go func() {
		defer func() { <-r.lookupSlot }()
		_, err := os.Lstat(filepath.Join(mountPoint, ".codexfold-absent-"+strings.ToLower(rand.Text())))
		result <- err
	}()
	select {
	case <-ctx.Done():
		return fmt.Errorf("look up a name in the mount: %w", ctx.Err())
	case err := <-result:
		switch {
		case err == nil:
			return errors.New("the mount shows a file that does not exist")
		case errors.Is(err, os.ErrNotExist):
			return nil
		default:
			return err
		}
	}
}

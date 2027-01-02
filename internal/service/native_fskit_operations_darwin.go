//go:build darwin

package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/mountid"
	"golang.org/x/sys/unix"
)

type nativeFSKitOperations struct {
	mountStateProbe chan struct{}
	filesystemType  string
}

func defaultNativeFSKitOperations() (NativeFSKitOperations, error) {
	return nativeFSKitOperationsForType(NativeFSKitMountType)
}

func nativeFSKitOperationsForType(filesystemType string) (NativeFSKitOperations, error) {
	if !ValidNativeFSKitMountType(filesystemType) {
		return nil, errors.New("invalid native FSKit mount type")
	}
	return &nativeFSKitOperations{
		mountStateProbe: make(chan struct{}, 1),
		filesystemType:  filesystemType,
	}, nil
}

func (*nativeFSKitOperations) DaemonHealthy(ctx context.Context, resourcePath string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	client, err := fskitproto.DialResourceContext(ctx, resourcePath, 2*time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	_, err = client.CallContext(ctx, fskitproto.OpPing, nil)
	return err
}

func (operations *nativeFSKitOperations) MountState(ctx context.Context, mountPoint string, timeout time.Duration) (NativeFSKitMountState, error) {
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return boundedNativeFSKitMountState(ctx, timeout, operations.mountStateProbe, func(probeCtx context.Context) (NativeFSKitMountState, error) {
		return probeNativeFSKitMountState(probeCtx, mountPoint)
	})
}

type nativeFSKitMountStateResult struct {
	state NativeFSKitMountState
	err   error
}

func boundedNativeFSKitMountState(
	ctx context.Context,
	timeout time.Duration,
	probeSlot chan struct{},
	probe func(context.Context) (NativeFSKitMountState, error),
) (NativeFSKitMountState, error) {
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case probeSlot <- struct{}{}:
	default:
		return NativeFSKitMountState{}, ErrNativeFSKitMountProbeInProgress
	}
	result := make(chan nativeFSKitMountStateResult, 1)
	go func() {
		defer func() { <-probeSlot }()
		state, err := probe(probeCtx)
		result <- nativeFSKitMountStateResult{state: state, err: err}
	}()
	select {
	case result := <-result:
		return result.state, result.err
	case <-probeCtx.Done():
		return NativeFSKitMountState{}, fmt.Errorf("native FSKit mount health probe exceeded %s: %w", timeout, probeCtx.Err())
	}
}

func probeNativeFSKitMountState(_ context.Context, mountPoint string) (NativeFSKitMountState, error) {
	return lookupNativeFSKitMountState(mountPoint)
}

// lookupNativeFSKitMountState reads the kernel mount table with MNT_NOWAIT.
// Exact mount paths must be matched without filesystem access, including
// EvalSymlinks (which performs Lstat). Probing the live FSKit mount competes
// with Codex I/O and can turn a healthy but busy mount into a recovery incident.
// Only an unmatched caller-supplied alias may require path resolution.
func lookupNativeFSKitMountState(mountPoint string) (NativeFSKitMountState, error) {
	count, err := unix.Getfsstat(nil, unix.MNT_NOWAIT)
	if err != nil {
		return NativeFSKitMountState{}, err
	}
	stats := make([]unix.Statfs_t, count+8)
	count, err = unix.Getfsstat(stats, unix.MNT_NOWAIT)
	if err != nil {
		return NativeFSKitMountState{}, err
	}
	return nativeFSKitMountStateFromTable(mountPoint, stats[:count], canonicalMountPath), nil
}

func nativeFSKitMountStateFromTable(
	mountPoint string,
	stats []unix.Statfs_t,
	resolvePath func(string) string,
) NativeFSKitMountState {
	lookup := func(wanted string) NativeFSKitMountState {
		for _, stat := range stats {
			// Kernel mount names are already authoritative. Resolving them can
			// block on unrelated network/removable volumes, not just our mount.
			if filepath.Clean(unix.ByteSliceToString(stat.Mntonname[:])) != wanted {
				continue
			}
			filesystem := strings.ToLower(unix.ByteSliceToString(stat.Fstypename[:]))
			spare := mountid.IsSpare(filesystem, unix.ByteSliceToString(stat.Mntfromname[:]))
			owned := filesystem == "codexfold" || spare
			return NativeFSKitMountState{Mounted: true, Owned: owned, Healthy: owned, Spare: spare}
		}
		return NativeFSKitMountState{}
	}

	wanted := filepath.Clean(mountPoint)
	if state := lookup(wanted); state.Mounted {
		return state
	}
	if len(stats) == 0 {
		return NativeFSKitMountState{}
	}
	// Preserve aliases such as /tmp -> /private/tmp without resolving any
	// entry in the mount table or touching an already matched mount root.
	if resolved := filepath.Clean(resolvePath(mountPoint)); resolved != wanted {
		return lookup(resolved)
	}
	return NativeFSKitMountState{}
}

func (operations *nativeFSKitOperations) Mount(ctx context.Context, resourcePath string, mountPoint string) error {
	if err := os.MkdirAll(mountPoint, 0o700); err != nil {
		return err
	}
	output, err := RunWithoutWaiting(ctx, "/sbin/mount", nativeFSKitMountArguments("nobrowse", operations.filesystemType, resourcePath, mountPoint)...)
	if err != nil {
		return nativeFSKitMountError(err, output)
	}
	return nil
}

// WithinTime makes a system call that reads the mount table. It does not return
// while an unmount waits for an extension that hangs.
func WithinTime[T any](limit time.Duration, call func() (T, error)) (T, error) {
	type outcome struct {
		value T
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		value, err := call()
		done <- outcome{value, err}
	}()
	select {
	case result := <-done:
		return result.value, result.err
	case <-time.After(limit):
		var none T
		return none, fmt.Errorf("the mount table cannot be read: %w", context.DeadlineExceeded)
	}
}

// RunWithoutWaiting runs a command that may get stuck inside the kernel, as
// mount and umount do when the extension hangs. Nothing can end such a command,
// so it is left behind when the time is up, and goes once the kernel lets it.
func RunWithoutWaiting(ctx context.Context, name string, arguments ...string) ([]byte, error) {
	type outcome struct {
		output []byte
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		output, err := exec.CommandContext(ctx, name, arguments...).CombinedOutput()
		done <- outcome{output, err}
	}()
	select {
	case result := <-done:
		return result.output, result.err
	case <-ctx.Done():
	}
	select {
	case result := <-done:
		return result.output, result.err
	case <-time.After(time.Second):
		return nil, fmt.Errorf("%s does not return: %w", filepath.Base(name), ctx.Err())
	}
}

func nativeFSKitMountError(commandErr error, output []byte) error {
	detail := strings.TrimSpace(string(output))
	if strings.Contains(detail, "Module ") && strings.Contains(detail, " is disabled") {
		return fmt.Errorf("%w: FSKit module is disabled by macOS: %s; enable CodexFoldFSKit FSKit Modules in System Settings > General > Login Items & Extensions, then retry", commandErr, detail)
	}
	return fmt.Errorf("%w: %s", commandErr, detail)
}

// With nobrowse the Finder shows no disk, which somebody could eject.
func nativeFSKitMountArguments(options string, filesystemType string, resourcePath string, mountPoint string) []string {
	// The mount type is part of the signed FSKit module's Info.plist. An
	// environment-only suffix does not register a second personality and makes
	// fskitd reject the module as disabled.
	return []string{"-F", "-o", options, "-t", filesystemType, resourcePath, mountPoint}
}

// MountFSKitReadOnly mounts through the extension so that nothing can be changed.
func MountFSKitReadOnly(ctx context.Context, filesystemType, resourcePath, folder string) error {
	arguments := nativeFSKitMountArguments("rdonly,nobrowse", filesystemType, resourcePath, folder)
	if output, err := RunWithoutWaiting(ctx, "/sbin/mount", arguments...); err != nil {
		return nativeFSKitMountError(err, output)
	}
	return nil
}

func (*nativeFSKitOperations) Unmount(ctx context.Context, mountPoint string, force bool) error {
	arguments := []string{mountPoint}
	if force {
		arguments = []string{"-f", mountPoint}
	}
	output, err := RunWithoutWaiting(ctx, "/sbin/umount", arguments...)
	if err != nil {
		// macOS detaches the volume itself once its extension exits, and a
		// graceful umount can finish just as its deadline expires. The mount
		// table decides whether the mount is gone, not the command's result.
		state, stateErr := WithinTime(2*time.Second, func() (NativeFSKitMountState, error) { return lookupNativeFSKitMountState(mountPoint) })
		if stateErr == nil && !state.Mounted {
			return nil
		}
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// UnmountNativeFSKit detaches an owned native FSKit mount that a stopped
// supervisor deliberately left behind. The supervisor no longer unmounts on
// shutdown (a restart must keep the session path present), so an explicit
// `stop` reclaims the mount here. A mount that is not owned by CodexFold, or
// one still serving a healthy daemon, is left untouched by the caller.
func UnmountNativeFSKit(ctx context.Context, mountPoint string, force bool) error {
	operations, err := defaultNativeFSKitOperations()
	if err != nil {
		return err
	}
	return operations.Unmount(ctx, mountPoint, force)
}

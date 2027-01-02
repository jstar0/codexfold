package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/mountid"
)

// MountSpare mounts the sessions through the NFS client of macOS, which needs
// neither the extension nor an administrator. It talks to a socket in the folder
// of the service. Nothing goes over the network.
func MountSpare(ctx context.Context, resourcePath, mountPoint string) error {
	socket := SpareSocketPath(resourcePath)
	if strings.ContainsAny(socket, ",<>") {
		return errors.New("mount_nfs cannot take the path of the socket: " + socket)
	}
	options := strings.Join([]string{
		"port=" + socket, "mountport=" + socket, "proto=ticotsord", "vers=3",
		"locallocks", "nobrowse", "noatime", "nodev", "nosuid", "intr", "mutejukebox", "rdirplus",
		"rsize=1048576", "wsize=1048576", "actimeo=1",
		// Otherwise a program hears of a full disk only when it closes the file,
		// and macOS may have written a later part of it and not an earlier one.
		"sync",
		// Programs wait for a service that is being restarted. If none comes back,
		// macOS ends the waiting after this many seconds and takes the mount away.
		"deadtimeout=600",
	}, ",")
	output, err := RunWithoutWaiting(ctx, "/sbin/mount_nfs", "-o", options, mountid.SpareSource(socket), mountPoint)
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// IsSpareMount tells whether mountPoint is mounted without the extension.
func IsSpareMount(mountPoint string) bool {
	state, err := WithinTime(2*time.Second, func() (NativeFSKitMountState, error) { return lookupNativeFSKitMountState(mountPoint) })
	return err == nil && state.Spare
}

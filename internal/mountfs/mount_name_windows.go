package mountfs

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/jstar0/codexfold/internal/junction"
	"golang.org/x/sys/windows"
)

// mountLabel marks the mount points of CodexFold, so that one left behind by a
// power loss can be told from the mount point of a disk that is unplugged.
const mountLabel = "CodexFold"

// nameMount waits for the mount and then makes the mount point lead to the
// name Windows gave the volume. WinFsp writes a device name instead. Windows
// accepts that at first, but drops the mount from its records as soon as any
// program lists the volumes of the computer; from then on it no longer tells
// Codex the real path of a session, and Codex refuses to resume it.
func nameMount(mountPoint string, stop <-chan struct{}) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		err := tryNameMount(mountPoint)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("give the mount its volume name: %w", err)
		}
		select {
		case <-stop:
			return errors.New("the mount ended while it was starting")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func tryNameMount(mountPoint string) error {
	target, _, err := junction.Get(mountPoint)
	if err != nil {
		return err
	}
	if !isDeviceVolume(target) {
		return fmt.Errorf("the mount point leads to %s", target)
	}
	name, err := volumeName(strings.TrimSuffix(target, `\`))
	if err != nil {
		return err
	}
	return junction.Set(mountPoint, `\??\`+name+`\`, mountLabel)
}

func isDeviceVolume(target string) bool {
	return strings.HasPrefix(strings.ToLower(target), `\device\volume{`)
}

// volumeName returns the Volume{…} name that leads to device.
func volumeName(device string) (string, error) {
	names, err := dosDevices("")
	if err != nil {
		return "", err
	}
	for _, name := range names {
		if !strings.HasPrefix(name, "Volume{") {
			continue
		}
		// A volume may disappear while the others are looked at.
		if targets, err := dosDevices(name); err == nil && len(targets) > 0 && strings.EqualFold(targets[0], device) {
			return name, nil
		}
	}
	return "", errors.New("Windows has no volume name for the mount")
}

// dosDevices returns what name leads to, or every name when it is empty.
func dosDevices(name string) ([]string, error) {
	var pointer *uint16
	if name != "" {
		var err error
		if pointer, err = windows.UTF16PtrFromString(name); err != nil {
			return nil, err
		}
	}
	for size := 1 << 14; ; size *= 2 {
		buffer := make([]uint16, size)
		n, err := windows.QueryDosDevice(pointer, &buffer[0], uint32(len(buffer)))
		if errors.Is(err, windows.ERROR_INSUFFICIENT_BUFFER) && size < 1<<22 {
			continue
		}
		if err != nil {
			return nil, os.NewSyscallError("QueryDosDevice", err)
		}
		return strings.Split(strings.TrimRight(string(utf16.Decode(buffer[:n])), "\x00"), "\x00"), nil
	}
}

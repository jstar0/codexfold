package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// OpenFileInMount names one program that has a file open in the mount at
// mountPoint, or has one mapped. It asks the kernel about the processes and
// never the mount, which may not answer. Processes of other people are left out:
// they cannot use the mount.
func OpenFileInMount(mountPoint string) (string, error) {
	return openFileInMount("/proc", mountPoint)
}

func openFileInMount(proc, mountPoint string) (string, error) {
	mounts, err := os.ReadFile(filepath.Join(proc, "self/mountinfo"))
	if err != nil {
		return "", err
	}
	device := ""
	for line := range strings.Lines(string(mounts)) {
		if fields := strings.Fields(line); len(fields) >= 5 && filepath.Clean(unescapeLinuxMountField(fields[4])) == filepath.Clean(mountPoint) {
			device = fields[2] // The last one is on top.
		}
	}
	if device == "" {
		return "", errors.New("the mount is not in the list")
	}
	processes, err := filepath.Glob(filepath.Join(proc, "[0-9]*"))
	if err != nil {
		return "", err
	}
	for _, process := range processes {
		if hasOpenFile(process, device) {
			name, _ := os.ReadFile(filepath.Join(process, "comm"))
			return fmt.Sprintf("%s (process %s)", strings.TrimSpace(string(name)), filepath.Base(process)), nil
		}
	}
	return "", nil
}

// hasOpenFile compares the device of the mount and not the path, which is
// another one for a program in a container.
func hasOpenFile(process, device string) bool {
	mounts, _ := os.ReadFile(filepath.Join(process, "mountinfo"))
	ours := map[string]bool{}
	for line := range strings.Lines(string(mounts)) {
		if fields := strings.Fields(line); len(fields) >= 3 && fields[2] == device {
			ours[fields[0]] = true
		}
	}
	if len(ours) == 0 {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(process, "fdinfo", "*"))
	for _, file := range files {
		data, _ := os.ReadFile(file)
		for line := range strings.Lines(string(data)) {
			if id, found := strings.CutPrefix(line, "mnt_id:"); found && ours[strings.TrimSpace(id)] {
				return true
			}
		}
	}
	// A mapped file stays in use after it was closed. Here the numbers of the
	// device are hexadecimal.
	major, minor, _ := strings.Cut(device, ":")
	majorNumber, majorErr := strconv.ParseUint(major, 10, 32)
	minorNumber, minorErr := strconv.ParseUint(minor, 10, 32)
	if errors.Join(majorErr, minorErr) != nil {
		return false
	}
	mapped := fmt.Sprintf("%02x:%02x", majorNumber, minorNumber)
	maps, _ := os.ReadFile(filepath.Join(process, "maps"))
	for line := range strings.Lines(string(maps)) {
		if fields := strings.Fields(line); len(fields) >= 4 && fields[3] == mapped {
			return true
		}
	}
	return false
}

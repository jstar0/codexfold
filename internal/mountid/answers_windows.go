package mountid

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows cannot cancel a request that WinFsp has handed to the service. A
// program that reads from the mount of a service that hangs therefore hangs
// too, and cannot even be ended. Waiting for a pipe can be cancelled, so whoever
// wants to know how the service is asks there first.

// ErrNoMountYet means that there is a service, and its mount is not usable.
var ErrNoMountYet = errors.New("the service has no mount yet")

// Answers reports whether the service of the mount at mountPoint still answers.
// When it does not, nothing in the mount may be touched.
func Answers(mountPoint string, timeout time.Duration) error {
	if mount := own.Load(); mount != nil && strings.EqualFold(filepath.Clean(mountPoint), mount.MountPoint) {
		return nil
	}
	name, err := pipeName(mountPoint)
	if err != nil {
		return err
	}
	answers := make(chan error, 1)
	deadline := time.Now().Add(timeout)
	go func() {
		for {
			pipe, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING,
				windows.SECURITY_SQOS_PRESENT|windows.SECURITY_ANONYMOUS, 0)
			if errors.Is(err, windows.ERROR_PIPE_BUSY) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond) // It is answering someone else.
				continue
			}
			if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
				err = errors.New("no service answers for it")
			}
			if err != nil {
				answers <- err
				return
			}
			file := os.NewFile(uintptr(pipe), "service")
			value, err := io.ReadAll(io.LimitReader(file, 256))
			_ = file.Close()
			if err == nil || errors.Is(err, windows.ERROR_BROKEN_PIPE) {
				if err = Validate(value); len(value) == 0 {
					err = ErrNoMountYet
				}
			}
			answers <- err
			return
		}
	}()
	select {
	case err := <-answers:
		return err
	case <-time.After(timeout):
		return fmt.Errorf("%w within %s", ErrSilent, timeout)
	}
}

// listen answers for mount until end is called.
func listen(mount Own) (end func(), err error) {
	name, err := pipeName(mount.MountPoint)
	if err != nil {
		return nil, err
	}
	security, err := ownerOnly()
	if err != nil {
		return nil, err
	}
	open := func(flags uint32) (windows.Handle, error) {
		return windows.CreateNamedPipe(name, windows.PIPE_ACCESS_OUTBOUND|flags,
			windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, windows.PIPE_UNLIMITED_INSTANCES, 256, 0, 0, security)
	}
	pipe, err := open(windows.FILE_FLAG_FIRST_PIPE_INSTANCE)
	if err != nil {
		return nil, fmt.Errorf("answer for the mount: %w", err)
	}
	var ended atomic.Bool
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			err := windows.ConnectNamedPipe(pipe, nil)
			if ended.Load() {
				_ = windows.CloseHandle(pipe)
				return
			}
			// The next one is there before this one goes, so that nobody ever
			// finds none.
			connected, asked := pipe, err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED)
			pipe, err = open(0)
			if asked {
				go answer(connected, mount.Identity)
			} else {
				_ = windows.CloseHandle(connected)
			}
			if err != nil {
				return
			}
		}
	}()
	return func() {
		ended.Store(true)
		// Wake it up by asking.
		_ = Answers(mount.MountPoint, time.Second)
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}, nil
}

func answer(pipe windows.Handle, identity func() ([]byte, error)) {
	defer windows.CloseHandle(pipe)
	value, err := identity()
	if err != nil {
		return
	}
	var written uint32
	if windows.WriteFile(pipe, value, &written, nil) == nil {
		// Closing the pipe drops what has not been read.
		_ = windows.FlushFileBuffers(pipe)
	}
}

func pipeName(mountPoint string) (*uint16, error) {
	return objectName(`\\.\pipe\codexfold-`, mountPoint)
}

func objectName(prefix, mountPoint string) (*uint16, error) {
	absolute, err := filepath.Abs(mountPoint)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256([]byte(strings.ToLower(absolute)))
	return windows.UTF16PtrFromString(prefix + hex.EncodeToString(digest[:16]))
}

// ownerOnly lets in the person whose service this is, and the system.
func ownerOnly() (*windows.SecurityAttributes, error) {
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;OW)(A;;GA;;;SY)")
	if err != nil {
		return nil, err
	}
	security := &windows.SecurityAttributes{SecurityDescriptor: descriptor}
	security.Length = uint32(unsafe.Sizeof(*security))
	return security, nil
}

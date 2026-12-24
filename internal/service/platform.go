package service

import (
	"context"
	"errors"
	"runtime"
)

type Platform string

const (
	PlatformLaunchd Platform = "launchd"
	PlatformSystemd Platform = "systemd-user"
	PlatformWindows Platform = "windows"
)

// ErrNotBuilt marks a part of a platform nobody has written yet. Return it
// instead of guessing: callers show it, and the tests skip on it.
var ErrNotBuilt = errors.New("CodexFold has no mount and no service on this system yet")

// Format is the file a service manager reads to know what to run.
type Format interface {
	// Render writes the file. ServeArguments gives the command line, which is
	// the same everywhere.
	Render(Options) ([]byte, error)
	// Binary and Label read back what Render wrote.
	Binary(definition []byte) (string, error)
	Label(path string, definition []byte) (string, error)
}

// Adapter runs the filesystem service under one service manager.
type Adapter interface {
	// DefinitionPath is where the file of the service called label belongs.
	DefinitionPath(label string) (string, error)
	// Start returns once the mount is healthy and served by the installed
	// program. If it fails, it leaves nothing running.
	Start(ctx context.Context, definitionPath, mountPoint string) error
	// Stop ends the service and takes the mount away.
	Stop(ctx context.Context, definitionPath string) error
	// Status only looks. Problems go into the Status, not into the error.
	Status(ctx context.Context, definitionPath, mountPoint string) (Status, error)
}

func CurrentPlatform() (Platform, error) {
	switch runtime.GOOS {
	case "darwin":
		return PlatformLaunchd, nil
	case "linux":
		return PlatformSystemd, nil
	case "windows":
		return PlatformWindows, nil
	default:
		return "", errors.New("CodexFold has no filesystem service on this system")
	}
}

func formatOf(platform Platform) (Format, error) {
	switch platform {
	case PlatformLaunchd:
		return launchdFormat{}, nil
	case PlatformSystemd:
		return systemdFormat{}, nil
	case PlatformWindows:
		return windowsFormat{}, nil
	default:
		return nil, errors.New("unknown service platform")
	}
}

func RenderDefinition(platform Platform, options Options) ([]byte, error) {
	format, err := formatOf(platform)
	if err != nil {
		return nil, err
	}
	return format.Render(options)
}

type launchdFormat struct{}

func (launchdFormat) Render(options Options) ([]byte, error) { return RenderLaunchd(options) }

func (launchdFormat) Binary(definition []byte) (string, error) {
	return launchdDefinitionBinary(definition)
}

func (launchdFormat) Label(_ string, definition []byte) (string, error) {
	return launchdDefinitionLabel(definition)
}

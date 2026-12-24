package service

import (
	"errors"
	"runtime"
)

type Platform string

const (
	PlatformLaunchd Platform = "launchd"
	PlatformSystemd Platform = "systemd-user"
)

func CurrentPlatform() (Platform, error) {
	switch runtime.GOOS {
	case "darwin":
		return PlatformLaunchd, nil
	case "linux":
		return PlatformSystemd, nil
	default:
		return "", errors.New("transparent filesystem services are supported only on macOS and Linux")
	}
}

func RenderDefinition(platform Platform, options Options) ([]byte, error) {
	switch platform {
	case PlatformLaunchd:
		return RenderLaunchd(options)
	case PlatformSystemd:
		return RenderSystemd(options)
	default:
		return nil, errors.New("unknown service platform")
	}
}

package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/jstar0/codexfold/internal/service"
)

// launchdAdapter runs the service as a LaunchAgent. With the FSKit App there
// are two: the daemon, and a supervisor that keeps its mount in place.
type launchdAdapter struct{}

func (launchdAdapter) DefinitionPath(label string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", label+".plist"), nil
}

func (adapter launchdAdapter) Start(ctx context.Context, definitionPath, mountPoint string) error {
	frontend, err := service.DefinitionFrontend(service.PlatformLaunchd, definitionPath)
	if err != nil {
		return err
	}
	label, err := service.DefinitionLabel(service.PlatformLaunchd, definitionPath)
	if err != nil {
		return err
	}
	manager := service.Manager{}
	if frontend == "native-fskit" {
		supervisorLabel := nativeFSKitSupervisorLabel(label)
		supervisorDefinition := nativeFSKitSupervisorDefinitionPath(definitionPath)
		_ = manager.Bootout(ctx, supervisorDefinition)
		_ = manager.Bootout(ctx, definitionPath)
		if err := manager.Enable(ctx, label); err != nil {
			return err
		}
		if err := manager.Enable(ctx, supervisorLabel); err != nil {
			return err
		}
		if err := manager.Bootstrap(ctx, definitionPath); err != nil {
			return err
		}
		if err := manager.Kickstart(ctx, label); err != nil {
			_ = manager.Bootout(ctx, definitionPath)
			return err
		}
		if err := manager.Bootstrap(ctx, supervisorDefinition); err != nil {
			_ = manager.Bootout(ctx, definitionPath)
			return err
		}
		if err := manager.Kickstart(ctx, supervisorLabel); err != nil {
			_ = manager.Bootout(ctx, supervisorDefinition)
			_ = manager.Bootout(ctx, definitionPath)
			return err
		}
		// By now the supervisor has mounted. Stopping the jobs alone leaves
		// that mount behind with no backend, and every read in it fails;
		// a failed start reclaims it exactly as an explicit stop does.
		if err := waitLaunchdNativeFSKitHealthy(ctx, manager, label, definitionPath, mountPoint, nativeFSKitStartupTimeout); err != nil {
			return errors.Join(err, adapter.Stop(ctx, definitionPath))
		}
		if err := service.VerifyBuild(service.PlatformLaunchd, definitionPath, mountPoint); err != nil {
			return errors.Join(err, adapter.Stop(ctx, definitionPath))
		}
		return nil
	}
	_ = manager.Bootout(ctx, definitionPath)
	if err := manager.Enable(ctx, label); err != nil {
		return err
	}
	if err := manager.Bootstrap(ctx, definitionPath); err != nil {
		return err
	}
	if err := manager.Kickstart(ctx, label); err != nil {
		_ = manager.Bootout(ctx, definitionPath)
		return err
	}
	if _, err := manager.WaitHealthy(ctx, label, mountPoint, 15*time.Second); err != nil {
		_ = manager.Bootout(ctx, definitionPath)
		return err
	}
	if err := service.VerifyBuild(service.PlatformLaunchd, definitionPath, mountPoint); err != nil {
		_ = manager.Bootout(ctx, definitionPath)
		return err
	}
	return nil
}

func (launchdAdapter) Stop(ctx context.Context, definitionPath string) error {
	frontend, err := service.DefinitionFrontend(service.PlatformLaunchd, definitionPath)
	if err != nil {
		return err
	}
	if _, err := service.DefinitionLabel(service.PlatformLaunchd, definitionPath); err != nil {
		return err
	}
	if frontend == "native-fskit" {
		manager := service.Manager{}
		supervisorErr := manager.Bootout(ctx, nativeFSKitSupervisorDefinitionPath(definitionPath))
		daemonErr := manager.Bootout(ctx, definitionPath)
		// The supervisor preserves the owned mount on shutdown so a restart
		// keeps the session path present. An explicit stop reclaims that
		// mount here, otherwise the path would stay occupied by a dead
		// backend. Only unmount when CodexFold still owns it.
		var reclaimErr error
		if mountPoint, mountErr := service.DefinitionMountPoint(service.PlatformLaunchd, definitionPath); mountErr == nil && mountPoint != "" {
			reclaimErr = reclaimNativeFSKitMount(ctx, definitionPath, mountPoint)
		}
		return errors.Join(supervisorErr, daemonErr, reclaimErr)
	}
	return (service.Manager{}).Bootout(ctx, definitionPath)
}

func (launchdAdapter) Status(ctx context.Context, definitionPath, mountPoint string) (service.Status, error) {
	frontend, err := service.DefinitionFrontend(service.PlatformLaunchd, definitionPath)
	if err != nil {
		return service.Status{}, err
	}
	label, err := service.DefinitionLabel(service.PlatformLaunchd, definitionPath)
	if err != nil {
		return service.Status{}, err
	}
	manager := service.Manager{}
	status := manager.Status(ctx, label, mountPoint)
	if frontend == "native-fskit" {
		lockPaths, err := nativeFSKitLaunchdLockPaths(definitionPath)
		if err != nil {
			return service.Status{}, err
		}
		status = validateLaunchdChildProcess(status, lockPaths.daemon, "daemon")
		supervisor := validateLaunchdChildProcess(
			manager.Status(ctx, nativeFSKitSupervisorLabel(label), mountPoint),
			lockPaths.supervisor,
			"supervisor",
		)
		status.SupervisorRunning = supervisor.DaemonRunning
		status.SupervisorPID = supervisor.DaemonPID
		status.SupervisorError = supervisor.DaemonError
	}
	return status, nil
}

//go:build !darwin

package cli

import (
	"context"
	"errors"
	"io"

	"github.com/spf13/cobra"
)

func addLiveDaemonUpdateCommand(*cobra.Command) {}

func prepareFSKitAppPlatform(context.Context, string, string, bool) (fsKitAppTransaction, error) {
	return nil, errors.New("native FSKit app installation is available only on macOS")
}

func ensureFSKitMenuBarResidency(context.Context, string) FSKitResidencyServiceOutcome {
	return FSKitResidencyServiceOutcome{State: "unavailable", Detail: "CodexFold menu-bar residency is available only on macOS"}
}

func reclaimNativeFSKitMount(context.Context, string, string) error {
	return nil
}

func fsKitModuleProcessIDs(context.Context, string) ([]int, error) {
	return nil, nil
}

func reapIdleCodexFoldFSKitModuleProcesses(context.Context, string, []int) error {
	return nil
}

func requireLaunchableServiceBinary(context.Context, string, string) error {
	return nil
}

func fsKitExtensionIsMissing(context.Context, string) bool { return false }

func waitForFSKitExtension(context.Context, string, io.Writer) error { return nil }

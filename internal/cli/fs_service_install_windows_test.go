package cli

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/jstar0/codexfold/internal/service"
)

// An installation that fails puts the setting of WinFsp back, but only if it
// changed it itself and no earlier service still needs it.
func TestFailedInstallPutsTheMountSettingBack(t *testing.T) {
	allow, restore := allowMounts, restoreMountSetting
	defer func() { allowMounts, restoreMountSetting = allow, restore }()
	for name, test := range map[string]struct {
		changed, installed bool
		want               int
	}{
		"changed":           {changed: true, want: 1},
		"on already":        {},
		"service was there": {changed: true, installed: true},
	} {
		t.Run(name, func(t *testing.T) {
			restored := 0
			allowMounts = func(io.Writer) (bool, error) { return test.changed, nil }
			restoreMountSetting = func(io.Writer) error { restored++; return nil }
			root := t.TempDir()
			definition := filepath.Join(root, "definition.json")
			if test.installed {
				data, err := service.RenderDefinition(service.PlatformWindows, service.Options{
					Label: serviceLabel, BinaryPath: filepath.Join(root, "codexfold.exe"), CodexHome: filepath.Join(root, "codex"),
					StoreDir: filepath.Join(root, "store"), MountPoint: filepath.Join(root, "mount"),
					StdoutPath: filepath.Join(root, "out"), StderrPath: filepath.Join(root, "err"),
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(definition, data, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// The program that keeps the service running is not next to this
			// one, so the start fails before it reaches the Task Scheduler.
			_, err := runSetupCommand(t.Context(), newFSServiceInstallCommand(), "--apply", "--canonical-namespace",
				"--codex-home", filepath.Join(root, "codex"), "--definition", definition, "--binary", filepath.Join(root, "codexfold.exe"))
			if err == nil {
				t.Fatal("the installation did not fail")
			}
			if restored != test.want {
				t.Fatalf("put back %d times, want %d (%v)", restored, test.want, err)
			}
		})
	}
}

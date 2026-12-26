package service

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Every platform's service file has to give back what went into it. A platform
// that is not built yet is skipped, and tested as soon as it is.
func TestEveryPlatformReadsBackItsServiceFile(t *testing.T) {
	for _, platform := range []Platform{PlatformLaunchd, PlatformSystemd, PlatformWindows} {
		t.Run(string(platform), func(t *testing.T) {
			root := t.TempDir()
			options := Options{
				Label: "com.codexfold.fs", BinaryPath: filepath.Join(root, "Codex Fold %h", "codexfold"),
				CodexHome: filepath.Join(root, "home"), StoreDir: filepath.Join(root, "store"),
				MountPoint: filepath.Join(root, "mount"), StdoutPath: filepath.Join(root, "stdout.log"),
				StderrPath: filepath.Join(root, "stderr.log"),
			}
			format, err := formatOf(platform)
			if err != nil {
				t.Fatal(err)
			}
			definition, err := format.Render(options)
			if errors.Is(err, ErrNotBuilt) {
				t.Skip(err)
			}
			if err != nil {
				t.Fatal(err)
			}
			if binary, err := format.Binary(definition); err != nil || binary != options.BinaryPath {
				t.Fatalf("binary = %q, %v; want %q", binary, err, options.BinaryPath)
			}
			path := filepath.Join(root, options.Label+".service")
			if err := os.WriteFile(path, definition, 0o600); err != nil {
				t.Fatal(err)
			}
			arguments, err := DefinitionArguments(platform, path)
			if err != nil || len(arguments) == 0 || arguments[0] != options.BinaryPath {
				t.Fatalf("arguments = %q, %v", arguments, err)
			}
			if at := slices.Index(arguments, "--store"); at < 0 || at+1 == len(arguments) || arguments[at+1] != options.StoreDir {
				t.Fatalf("no store in %q", arguments)
			}
			// systemd takes the name from the file, launchd from its content.
			if label, err := format.Label(path, definition); err != nil || label != options.Label {
				t.Fatalf("label = %q, %v; want %q", label, err, options.Label)
			}
		})
	}
}

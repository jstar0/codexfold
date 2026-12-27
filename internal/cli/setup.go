package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"time"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/codexconfig"
	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/nsroots"
	"github.com/jstar0/codexfold/internal/service"
	"github.com/jstar0/codexfold/internal/sessionns"
	"github.com/spf13/cobra"
)

// The first window of every interface shows what these commands say and starts
// what they start. It decides nothing itself.

// SetupStatus says what is still missing. It is cheap enough to ask for every
// second.
type SetupStatus struct {
	// Active means that Codex already reads its sessions through CodexFold.
	Active bool `json:"active"`
	// Supported is false where this program cannot provide the folders.
	Supported bool `json:"supported"`
	// Missing names a package that has to be installed first.
	Missing string `json:"missing,omitempty"`
	// Codex is open, closed or unknown. Unknown is not closed.
	Codex string `json:"codex"`
	// CodexIn names the programs Codex runs in, as a person knows them.
	CodexIn []string `json:"codex_in,omitempty"`
	// CodexCompression is on, off, unset, or unknown when it cannot be changed.
	CodexCompression string `json:"codex_compression"`
	// AutoFold is what a person decided here before, or what CodexFold does.
	AutoFold bool `json:"auto_fold"`
}

// SetupCount is what is in the session folders before anything is folded.
type SetupCount struct {
	Bytes int64 `json:"bytes"`
	Files int   `json:"files"`
}

// SetupResult is how setting up ended.
type SetupResult struct {
	Active bool `json:"active"`
	// Problem is empty, codex_open, extension, missing_package, service, folders
	// or unfinished. Except after unfinished every session is where it was.
	Problem string `json:"problem,omitempty"`
	Detail  string `json:"detail,omitempty"`
	// CompressionFailed means that all but Codex's own compression was set.
	CompressionFailed bool `json:"compression_failed,omitempty"`
}

const (
	setupCodexOpen      = "codex_open"
	setupExtension      = "extension" // macOS has not been allowed to load it
	setupMissingPackage = "missing_package"
	setupService        = "service"
	setupFolders        = "folders"
	setupUnfinished     = "unfinished"
)

type setupOptions struct {
	home             string
	app              string // the App that carries the file system on macOS
	autoFold         bool
	compressionOff   bool
	assumeClosed     bool
	installArguments []string
}

func newSetupCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "setup",
		Short: "Set CodexFold up in one step, as its first window does",
	}
	command.AddCommand(newSetupStatusCommand(), newSetupCountCommand(), newSetupStartCommand())
	return command
}

func newSetupStatusCommand() *cobra.Command {
	var codexHome string
	var jsonOutput bool
	command := &cobra.Command{
		Use: "status", Short: "Say what is still missing, without changing anything", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			status, err := setupStatus(command.Context(), home)
			if err != nil {
				return err
			}
			if jsonOutput {
				return writeJSON(command, status)
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "active=%t supported=%t missing=%q codex=%s codex_in=%q codex_compression=%s auto_fold=%t\n",
				status.Active, status.Supported, status.Missing, status.Codex, status.CodexIn, status.CodexCompression, status.AutoFold)
			return err
		},
	}
	command.Flags().StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
	command.Flags().BoolVar(&jsonOutput, "json", false, "Emit JSON output")
	return command
}

func newSetupCountCommand() *cobra.Command {
	var codexHome string
	var jsonOutput bool
	command := &cobra.Command{
		Use: "count", Short: "Count the session files and their size; no file is opened", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			count, err := countSessions(command.Context(), home)
			if err != nil {
				return err
			}
			if jsonOutput {
				return writeJSON(command, count)
			}
			_, err = fmt.Fprintf(command.OutOrStdout(), "files=%d size=%s\n", count.Files, formatBytes(count.Bytes))
			return err
		},
	}
	command.Flags().StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
	command.Flags().BoolVar(&jsonOutput, "json", false, "Emit JSON output")
	return command
}

func newSetupStartCommand() *cobra.Command {
	var options setupOptions
	var codexHome string
	var apply, jsonOutput bool
	command := &cobra.Command{
		Use: "start", Short: "Install the service and take over the session folders", Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			if !apply {
				return errors.New("setup start requires --apply; setup status says what is still missing")
			}
			home, err := codex.ResolveHome(codexHome)
			if err != nil {
				return err
			}
			options.home = home
			result := startSetup(command.Context(), options)
			if jsonOutput {
				if err := writeJSON(command, result); err != nil {
					return err
				}
			} else if result.Active {
				line := "CodexFold is set up. You can open Codex again."
				if result.CompressionFailed {
					line += " Codex's own compression could not be turned off: " + result.Detail
				}
				if _, err := fmt.Fprintln(command.OutOrStdout(), line); err != nil {
					return err
				}
			}
			if !result.Active {
				return fmt.Errorf("%s: %s", result.Problem, result.Detail)
			}
			return nil
		},
	}
	flags := command.Flags()
	flags.StringVar(&codexHome, "codex-home", "", "Codex home directory; defaults to CODEX_HOME or ~/.codex")
	flags.StringVar(&options.app, "fskit-app", "", "Installed CodexFold App on macOS; defaults to ~/Applications/CodexFoldFSKit.app")
	flags.BoolVar(&options.autoFold, "auto-fold", true, "Fold sessions that have been idle for an hour")
	flags.BoolVar(&options.compressionOff, "codex-compression-off", false, "Turn off Codex's own compression, which works against folding")
	flags.BoolVar(&apply, "apply", false, "Set it up")
	flags.BoolVar(&jsonOutput, "json", false, "Emit JSON output")
	// For a home that no Codex uses, next to a service that must stay alone.
	flags.BoolVar(&options.assumeClosed, "assume-codex-closed", false, "")
	flags.StringArrayVar(&options.installArguments, "install-argument", nil, "")
	_ = flags.MarkHidden("assume-codex-closed")
	_ = flags.MarkHidden("install-argument")
	return command
}

func setupNamespace(home string) (sessionns.Options, error) { return namespaceOptions(home, "", "") }

func setupStatus(ctx context.Context, home string) (SetupStatus, error) {
	options, err := setupNamespace(home)
	if err != nil {
		return SetupStatus{}, err
	}
	// Folders that cannot be taken over are the business of start, which says why.
	folders, _ := sessionns.Inspect(options)
	status := SetupStatus{
		Active: folders.Active, Supported: mountfs.Available() || setupPlatform() == service.PlatformLaunchd,
		Missing: missingPackage(), Codex: "closed", CodexCompression: "unknown", AutoFold: true,
	}
	activity := codexActivityForUpdates(ctx)
	switch {
	case activity.Unknown:
		status.Codex = "unknown"
	case activity.Running:
		status.Codex, status.CodexIn = "open", activity.In
	}
	if state, err := codexconfig.ReadCompression(home); err == nil && codexconfig.CanChange(home) {
		status.CodexCompression = string(state)
	}
	if control, err := enroll.LoadControl(enroll.ControlPath(resolveFoldStore(home, ""))); err == nil && control.Present {
		status.AutoFold = control.Enabled
	}
	return status, nil
}

func setupPlatform() service.Platform {
	platform, _ := service.CurrentPlatform()
	return platform
}

// missingPackage is a variable for tests.
var missingPackage = func() string {
	if setupPlatform() != service.PlatformSystemd {
		return service.MissingDriver()
	}
	for _, name := range []string{"fusermount3", "fusermount"} {
		if _, err := exec.LookPath(name); err == nil {
			return ""
		}
	}
	return "fuse3"
}

// countSessions only asks for sizes. A folder that is not there holds nothing,
// but one that cannot be read must not look like an empty one.
func countSessions(ctx context.Context, home string) (SetupCount, error) {
	var count SetupCount
	for _, name := range nsroots.Names() {
		root := filepath.Join(home, name)
		// The folders are links once CodexFold provides them.
		if target, err := filepath.EvalSymlinks(root); err == nil {
			root = target
		}
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if errors.Is(err, os.ErrNotExist) {
				return nil // taken away in this moment, or never there
			}
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			count.Files++
			count.Bytes += info.Size()
			return nil
		})
		if err != nil {
			return SetupCount{}, err
		}
	}
	return count, nil
}

// What setting up does to the computer, replaceable in tests.
var (
	extensionIsMissing = fsKitExtensionIsMissing
	installForSetup    = installSetupService
	activateForSetup   = func(ctx context.Context, home string) error {
		_, err := runSetupCommand(ctx, newFSNamespaceActivateCommand(), "--codex-home", home, "--apply", "--json")
		return err
	}
)

// startSetup does what the installation guide used to ask for by hand: check,
// install and start the service, take over the folders. Up to the last step no
// session is touched, and that one moves folders and undoes itself.
func startSetup(ctx context.Context, options setupOptions) SetupResult {
	failed := func(problem string, err error) SetupResult {
		return SetupResult{Problem: problem, Detail: err.Error()}
	}
	namespace, err := setupNamespace(options.home)
	if err != nil {
		return failed(setupFolders, err)
	}
	store := resolveFoldStore(options.home, "")
	finished := func() SetupResult {
		result := SetupResult{Active: true}
		if options.compressionOff {
			if _, err := codexconfig.TurnCompressionOff(options.home, store); err != nil {
				result.CompressionFailed, result.Detail = true, err.Error()
			}
		}
		return result
	}
	if folders, err := sessionns.Inspect(namespace); err == nil && folders.Active {
		return finished() // it may have been interrupted just before that
	}
	if name := missingPackage(); name != "" {
		return SetupResult{Problem: setupMissingPackage, Detail: name}
	}
	if extensionIsMissing(ctx, options.app) {
		return SetupResult{Problem: setupExtension, Detail: "allow CodexFold in System Settings > General > Login Items & Extensions"}
	}
	codexIsClosed := func() error {
		if options.assumeClosed {
			return nil
		}
		activity := codexActivityForUpdates(ctx)
		if activity.Unknown {
			return errors.New("cannot tell whether Codex is closed")
		}
		if activity.Running {
			return fmt.Errorf("Codex is still open: %v", append(activity.In, activity.Observed...))
		}
		return nil
	}
	if err := codexIsClosed(); err != nil {
		return failed(setupCodexOpen, err)
	}
	// An interrupted move is put back first. What is in the way is better found
	// before anything is installed.
	if _, err := sessionns.Recover(namespace); err != nil {
		return failed(setupFolders, err)
	}
	if err := setAutoFold(store, options.autoFold); err != nil {
		return failed(setupService, err)
	}
	undo, err := installForSetup(ctx, options)
	if err != nil {
		return failed(setupService, err)
	}
	// Starting the service takes a while, long enough to open Codex again.
	problem, err := setupCodexOpen, codexIsClosed()
	if err == nil {
		problem, err = setupFolders, activateForSetup(ctx, options.home)
	}
	if err != nil {
		// Nothing may be served halfway, and an idle service helps nobody.
		if now, inspectErr := sessionns.Inspect(namespace); inspectErr != nil || now.Active || len(now.Missing) != 0 {
			return failed(setupUnfinished, errors.Join(err, inspectErr))
		}
		return failed(problem, errors.Join(err, undo()))
	}
	return finished()
}

// setAutoFold is said before the service starts, so it never folds what the
// person just decided to leave. Other settings from an earlier time stay.
func setAutoFold(store string, enabled bool) error {
	path := enroll.ControlPath(store)
	control, err := enroll.LoadControl(path)
	if err != nil {
		return err
	}
	if !control.Present {
		if enabled {
			return nil // what the service does by itself
		}
		control = enroll.Control{Interval: defaultServiceEnrollmentInterval, StableFor: time.Hour}
	}
	if control.Interval <= 0 {
		control.Interval = defaultServiceEnrollmentInterval
	}
	control.Enabled = enabled
	return enroll.SaveControl(path, control)
}

// installSetupService installs and starts the service. What it returns takes a
// service away again that was not there before.
func installSetupService(ctx context.Context, options setupOptions) (func() error, error) {
	platform, err := service.CurrentPlatform()
	if err != nil {
		return nil, err
	}
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if program, err = filepath.EvalSymlinks(program); err != nil {
		return nil, err
	}
	arguments := []string{"--codex-home", options.home, "--canonical-namespace", "--apply", "--json"}
	binary := program
	if platform == service.PlatformLaunchd {
		arguments = append(arguments, "--frontend", "native-fskit")
		if options.app != "" {
			arguments = append(arguments, "--fskit-app", options.app)
		}
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		// An App can be replaced or moved while its service runs.
		binary = filepath.Join(userHome, "Library", "Application Support", "CodexFold", "codexfold")
	} else if folder := filepath.Dir(program); platform == service.PlatformSystemd && !slices.Contains(filepath.SplitList(os.Getenv("PATH")), folder) {
		// Nobody expects a program they ran from Downloads to be needed there.
		userHome, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		binary = filepath.Join(userHome, ".local", "bin", "codexfold")
	}
	arguments = append(arguments, "--binary", binary)
	if binary != program {
		if err := os.MkdirAll(filepath.Dir(binary), 0o755); err != nil {
			return nil, err
		}
		arguments = append(arguments, "--binary-source", program)
	}
	arguments = append(arguments, options.installArguments...)
	command := newFSServiceInstallCommand()
	if err := command.ParseFlags(arguments); err != nil {
		return nil, err
	}
	label, _ := command.Flags().GetString("label")
	explicit, _ := command.Flags().GetString("definition")
	definition, err := resolveServiceDefinitionPathForLabel(explicit, label)
	if err != nil {
		return nil, err
	}
	_, statErr := os.Lstat(definition)
	hadService := !errors.Is(statErr, os.ErrNotExist)
	_, statErr = os.Lstat(binary)
	hadBinary := !errors.Is(statErr, os.ErrNotExist)
	output, err := runSetupCommand(ctx, newFSServiceInstallCommand(), arguments...)
	if err != nil {
		return nil, err
	}
	var installed FSServiceInstallResult
	if err := json.Unmarshal(output, &installed); err != nil {
		return nil, err
	}
	return func() error {
		if hadService {
			return nil
		}
		// The caller may have given up already.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		result := removeService(ctx, platform, installed.Path, installed.SupervisorPath)
		if !hadBinary {
			result = errors.Join(result, os.Remove(binary))
		}
		if installed.MountSettingChanged {
			result = errors.Join(result, restoreMountSetting(os.Stderr))
		}
		return result
	}, nil
}

// removeService stops the service and takes away what starts it at login.
func removeService(ctx context.Context, platform service.Platform, definitions ...string) error {
	result := stopPlatformService(ctx, platform, definitions[0])
	if platform == service.PlatformSystemd {
		unit := filepath.Base(definitions[0])
		if output, err := exec.CommandContext(ctx, "systemctl", "--user", "disable", unit).CombinedOutput(); err != nil {
			result = errors.Join(result, fmt.Errorf("disable %s: %w: %s", unit, err, bytes.TrimSpace(output)))
		}
	}
	if platform == service.PlatformWindows {
		return errors.Join(result, service.RemoveWindowsService(definitions[0]))
	}
	for _, path := range definitions {
		if path == "" {
			continue
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			result = errors.Join(result, err)
		}
	}
	return result
}

// runSetupCommand runs one of the ordinary commands in this process, so that
// setting up does exactly what the command does.
func runSetupCommand(ctx context.Context, command *cobra.Command, arguments ...string) ([]byte, error) {
	var output, messages bytes.Buffer
	command.SilenceErrors, command.SilenceUsage = true, true
	command.SetArgs(arguments)
	command.SetOut(&output)
	command.SetErr(&messages)
	if err := command.ExecuteContext(ctx); err != nil {
		if text := bytes.TrimSpace(messages.Bytes()); len(text) != 0 {
			err = fmt.Errorf("%w: %s", err, text)
		}
		return nil, err
	}
	return output.Bytes(), nil
}

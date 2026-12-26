package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/codexconfig"
	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/sessionns"
)

// setupHome is a made-up Codex home with one session in it.
func setupHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	day := filepath.Join(home, "sessions", "2026", "12", "27")
	if err := os.MkdirAll(day, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(day, "one.jsonl"), []byte("made up\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return home
}

type fakeSetup struct {
	installed, removed int
	install, activate  error
	moved              bool // whether the folders are taken over
	noExtension        bool
}

// replaceSetup keeps the test away from the computer's own service.
func replaceSetup(t *testing.T, fake *fakeSetup) {
	t.Helper()
	install, activate, missing, extension := installForSetup, activateForSetup, missingPackage, extensionIsMissing
	t.Cleanup(func() {
		installForSetup, activateForSetup, missingPackage, extensionIsMissing = install, activate, missing, extension
	})
	extensionIsMissing = func(context.Context, string) bool { return fake.noExtension }
	missingPackage = func() string { return "" }
	installForSetup = func(context.Context, setupOptions) (func() error, error) {
		if fake.install != nil {
			return nil, fake.install
		}
		fake.installed++
		return func() error { fake.removed++; return nil }, nil
	}
	activateForSetup = func(_ context.Context, home string) error {
		if fake.moved {
			for _, name := range []string{"sessions", "archived_sessions"} {
				if err := os.MkdirAll(filepath.Join(home, name), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Join(home, "fold-native"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(filepath.Join(home, name), filepath.Join(home, "fold-native", name)); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(home, "fold-fs", name), filepath.Join(home, name)); err != nil {
					t.Fatal(err)
				}
			}
		}
		return fake.activate
	}
}

func TestSetupStartTakesOverAndTurnsCompressionOff(t *testing.T) {
	withCodexClosed(t)
	home := setupHome(t)
	before := []byte("model = \"x\"\n\n[features]\nlocal_thread_store_compression = true\n")
	if err := os.WriteFile(filepath.Join(home, "config.toml"), before, 0o600); err != nil {
		t.Fatal(err)
	}
	fake := &fakeSetup{moved: true}
	replaceSetup(t, fake)
	result := startSetup(context.Background(), setupOptions{home: home, autoFold: true, compressionOff: true})
	if !result.Active || result.Problem != "" || result.CompressionFailed || fake.removed != 0 {
		t.Fatalf("result = %+v, setup = %+v", result, fake)
	}
	if state, err := codexconfig.ReadCompression(home); err != nil || state != codexconfig.CompressionOff {
		t.Fatalf("compression = %s, %v", state, err)
	}
	// With auto fold on there is nothing to say; the service knows its defaults.
	if _, err := os.Stat(enroll.ControlPath(resolveFoldStore(home, ""))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a policy was written: %v", err)
	}
	// Asking again installs nothing, but does what an interruption left out.
	if err := os.WriteFile(filepath.Join(home, "config.toml"), before, 0o600); err != nil {
		t.Fatal(err)
	}
	if again := startSetup(context.Background(), setupOptions{home: home, compressionOff: true}); !again.Active || fake.installed != 1 {
		t.Fatalf("again = %+v, installed %d times", again, fake.installed)
	}
	if state, err := codexconfig.ReadCompression(home); err != nil || state != codexconfig.CompressionOff {
		t.Fatalf("compression after an interruption = %s, %v", state, err)
	}
}

func TestSetupStartKeepsWhatThePersonDecided(t *testing.T) {
	withCodexClosed(t)
	home := setupHome(t)
	path := enroll.ControlPath(resolveFoldStore(home, ""))
	replaceSetup(t, &fakeSetup{moved: true})
	if result := startSetup(context.Background(), setupOptions{home: home}); !result.Active {
		t.Fatalf("result = %+v", result)
	}
	control, err := enroll.LoadControl(path)
	if err != nil || !control.Present || control.Enabled || control.Interval != defaultServiceEnrollmentInterval {
		t.Fatalf("control = %+v, %v; want auto fold off", control, err)
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Codex's settings were written without being asked: %v", err)
	}
	control.BatchSize, control.ArchivedOnly = 7, true
	if err := enroll.SaveControl(path, control); err != nil {
		t.Fatal(err)
	}
	if err := setAutoFold(resolveFoldStore(home, ""), true); err != nil {
		t.Fatal(err)
	}
	if control, err = enroll.LoadControl(path); err != nil || !control.Enabled || control.BatchSize != 7 || !control.ArchivedOnly {
		t.Fatalf("control = %+v, %v; want the other settings kept", control, err)
	}
}

// Every way to fail leaves the sessions where they are and says so, except the
// one that says it is unfinished.
func TestSetupStartFailures(t *testing.T) {
	broken := errors.New("broken")
	for name, test := range map[string]struct {
		fake             fakeSetup
		prepare          func(home string)
		missing          string
		activity         []codexActivity // one per look, the last one stays
		problem          string
		installs, undoes int
	}{
		"Codex is open":            {activity: []codexActivity{{Running: true}}, problem: setupCodexOpen},
		"nobody can tell":          {activity: []codexActivity{{Unknown: true}}, problem: setupCodexOpen},
		"Codex was opened again":   {activity: []codexActivity{{}, {Running: true}}, problem: setupCodexOpen, installs: 1, undoes: 1},
		"a package is missing":     {missing: "fuse3", problem: setupMissingPackage},
		"macOS was not allowed":    {fake: fakeSetup{noExtension: true}, problem: setupExtension},
		"the service cannot start": {fake: fakeSetup{install: broken}, problem: setupService},
		"the folders stay":         {fake: fakeSetup{activate: broken}, problem: setupFolders, installs: 1, undoes: 1},
		"halfway":                  {fake: fakeSetup{activate: broken, moved: true}, problem: setupUnfinished, installs: 1},
		"the folder is a link": {prepare: func(home string) {
			_ = os.Rename(filepath.Join(home, "sessions"), filepath.Join(home, "elsewhere"))
			_ = os.Symlink(filepath.Join(home, "elsewhere"), filepath.Join(home, "sessions"))
		}, problem: setupFolders},
		"a broken policy": {prepare: func(home string) {
			path := enroll.ControlPath(resolveFoldStore(home, ""))
			_ = os.MkdirAll(filepath.Dir(path), 0o700)
			_ = os.WriteFile(path, []byte("{"), 0o600)
		}, problem: setupService},
	} {
		t.Run(name, func(t *testing.T) {
			withCodexClosed(t)
			if len(test.activity) != 0 {
				codexActivityForUpdates = func(context.Context) codexActivity {
					now := test.activity[0]
					if len(test.activity) > 1 {
						test.activity = test.activity[1:]
					}
					return now
				}
			}
			home := setupHome(t)
			if test.prepare != nil {
				test.prepare(home)
			}
			replaceSetup(t, &test.fake)
			missingPackage = func() string { return test.missing }
			result := startSetup(context.Background(), setupOptions{home: home, compressionOff: true})
			if result.Active || result.Problem != test.problem || result.Detail == "" {
				t.Errorf("result = %+v, want problem %s", result, test.problem)
			}
			if test.fake.installed != test.installs || test.fake.removed != test.undoes {
				t.Errorf("installed %d and removed %d times, want %d and %d", test.fake.installed, test.fake.removed, test.installs, test.undoes)
			}
			if test.problem != setupUnfinished {
				if data, err := os.ReadFile(filepath.Join(home, "sessions", "2026", "12", "27", "one.jsonl")); err != nil || string(data) != "made up\n" {
					t.Errorf("the session reads %q, %v", data, err)
				}
			}
			if _, err := os.Stat(filepath.Join(home, "config.toml")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("Codex's settings were written: %v", err)
			}
		})
	}
}

// A compression that cannot be turned off is worth a word, not a failed setup.
func TestSetupStartSaysWhenCompressionStays(t *testing.T) {
	withCodexClosed(t)
	home := setupHome(t)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("features = 3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	replaceSetup(t, &fakeSetup{moved: true})
	result := startSetup(context.Background(), setupOptions{home: home, compressionOff: true})
	if !result.Active || !result.CompressionFailed || result.Detail == "" {
		t.Fatalf("result = %+v", result)
	}
}

func TestSetupStatusAndCount(t *testing.T) {
	previous := codexActivityForUpdates
	codexActivityForUpdates = func(context.Context) codexActivity {
		return codexActivity{Running: true, Observed: []string{"cli"}, In: []string{"Ghostty"}}
	}
	t.Cleanup(func() { codexActivityForUpdates = previous })
	home := setupHome(t)
	output, err := runSetupCommand(context.Background(), NewRootCommand(), "setup", "status", "--codex-home", home, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var status SetupStatus
	if err := json.Unmarshal(output, &status); err != nil {
		t.Fatal(err)
	}
	if status.Active || status.Codex != "open" || !slices.Equal(status.CodexIn, []string{"Ghostty"}) || status.CodexCompression != "unset" || !status.AutoFold {
		t.Fatalf("status = %+v", status)
	}
	// Links and folders hold nothing of their own, and a missing folder is empty.
	if err := os.Symlink("one.jsonl", filepath.Join(home, "sessions", "2026", "12", "27", "link")); err != nil {
		t.Fatal(err)
	}
	if output, err = runSetupCommand(context.Background(), NewRootCommand(), "setup", "count", "--codex-home", home, "--json"); err != nil {
		t.Fatal(err)
	}
	var count SetupCount
	if err := json.Unmarshal(output, &count); err != nil || count != (SetupCount{Bytes: 8, Files: 1}) {
		t.Fatalf("count = %+v, %v", count, err)
	}
	if entries, _ := os.ReadDir(home); len(entries) != 1 {
		t.Fatalf("asking left something behind: %v", entries)
	}
}

// A folder nobody may read must not look like one without sessions.
func TestSetupCountDoesNotCallAnUnreadableFolderEmpty(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("taking the permission away stops nobody here")
	}
	home := setupHome(t)
	closed := filepath.Join(home, "sessions", "2026")
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	if count, err := countSessions(context.Background(), home); err == nil {
		t.Fatalf("count = %+v without an error", count)
	}
}

func TestSetupStartNeedsApply(t *testing.T) {
	home := setupHome(t)
	if _, err := runSetupCommand(context.Background(), NewRootCommand(), "setup", "start", "--codex-home", home); err == nil || !strings.Contains(err.Error(), "--apply") {
		t.Fatalf("error = %v", err)
	}
	options, err := setupNamespace(home)
	if err != nil {
		t.Fatal(err)
	}
	if folders, err := sessionns.Inspect(options); err != nil || folders.Active {
		t.Fatalf("folders = %+v, %v", folders, err)
	}
}

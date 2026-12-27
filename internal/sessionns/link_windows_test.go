package sessionns

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestALinkNeverReplacesAnything(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	writeFixture(t, filepath.Join(target, "a.bin"), "a\n")
	file, folder := filepath.Join(root, "file"), filepath.Join(root, "folder")
	writeFixture(t, file, "mine\n")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, taken := range []string{file, folder} {
		if err := createNamespaceLink(target, taken); err == nil {
			t.Fatalf("%s was replaced", taken)
		}
		if _, err := os.Lstat(unfinishedLink(taken)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the unfinished link was left: %v", err)
		}
	}
	assertFile(t, file, "mine\n")
	link := filepath.Join(root, "link")
	if err := createNamespaceLink(target, link); err != nil {
		t.Fatal(err)
	}
	assertLink(t, link, target)
	assertFile(t, filepath.Join(link, "a.bin"), "a\n")
}

// What a crash leaves at each point of making the link, with the session folder
// already moved away. Recover brings it back and leaves nothing behind.
func TestRecoverAfterACrashWhileALinkWasMade(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, target, link string){
		"before it": func(*testing.T, string, string) {},
		"folder made": func(t *testing.T, _, link string) {
			if err := os.Mkdir(unfinishedLink(link), 0o700); err != nil {
				t.Fatal(err)
			}
		},
		"link made": func(t *testing.T, target, link string) {
			if err := createNamespaceLink(target, unfinishedLink(link)); err != nil {
				t.Fatal(err)
			}
		},
		"link named": func(t *testing.T, target, link string) {
			if err := createNamespaceLink(target, link); err != nil {
				t.Fatal(err)
			}
		},
		// Up to 0.6.8 the folder had the name of the link from the start.
		"folder with the final name": func(t *testing.T, _, link string) {
			if err := os.Mkdir(link, 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			options := Options{Home: home, Mount: filepath.Join(home, "fold-fs"), NativeRoot: filepath.Join(home, "fold-native")}
			writeFixture(t, filepath.Join(options.NativeRoot, "sessions", "a.bin"), "a\n")
			if err := writeJournal(options, journal{Version: 1, Action: actionActivate}); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(home, "sessions")
			leave(t, filepath.Join(options.Mount, "sessions"), link)
			result, err := Recover(options)
			if err != nil || result.Active || !result.Recovered {
				t.Fatalf("recovery = %#v err=%v", result, err)
			}
			assertFile(t, filepath.Join(home, "sessions", "a.bin"), "a\n")
			for _, path := range []string{unfinishedLink(link), journalPath(options)} {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("%s was left: %v", path, err)
				}
			}
		})
	}
}

// Windows does not rename a folder while a file in it is open, as it is for a
// moment when a scanner or Codex reads it.
func TestDeactivateAndRecoverWaitForAnOpenFile(t *testing.T) {
	for _, step := range []struct {
		name string
		run  func(Options) (Result, error)
	}{{"deactivate", Deactivate}, {"recover", func(options Options) (Result, error) {
		if err := writeJournal(options, journal{Version: 1, Action: actionDeactivate}); err != nil {
			return Result{}, err
		}
		return Recover(options)
	}}} {
		t.Run(step.name, func(t *testing.T) {
			home := filepath.Join(t.TempDir(), "home")
			options := Options{Home: home, Mount: filepath.Join(home, "fold-fs"), NativeRoot: filepath.Join(home, "fold-native"), MountProbe: healthyMountProbe}
			writeFixture(t, filepath.Join(home, "sessions", "a.bin"), "a\n")
			for _, name := range []string{"sessions", "archived_sessions"} {
				if err := os.MkdirAll(filepath.Join(options.Mount, name), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if result, err := Activate(options); err != nil || !result.Active {
				t.Fatalf("activate = %#v err=%v", result, err)
			}
			name, err := windows.UTF16PtrFromString(filepath.Join(options.NativeRoot, "sessions", "a.bin"))
			if err != nil {
				t.Fatal(err)
			}
			held, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
			if err != nil {
				t.Fatal(err)
			}
			time.AfterFunc(300*time.Millisecond, func() { _ = windows.CloseHandle(held) })
			if result, err := step.run(options); err != nil || result.Active {
				t.Fatalf("%s = %#v err=%v", step.name, result, err)
			}
			assertFile(t, filepath.Join(home, "sessions", "a.bin"), "a\n")
		})
	}
}

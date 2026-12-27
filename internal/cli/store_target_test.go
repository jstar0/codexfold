package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRollbackRefusesATargetInTheStore(t *testing.T) {
	home := t.TempDir()
	store := filepath.Join(home, "fold-store")
	inside, outside := filepath.Join(store, "fs", "retired"), filepath.Join(home, "fold-store-2", "sessions")
	for _, folder := range []string{inside, outside} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := func(name, target string) string {
		t.Helper()
		path := filepath.Join(home, name)
		if runtime.GOOS == "windows" {
			if output, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, output)
			}
		} else if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	toStore, intoStore, elsewhere := link("to-store", store), link("into-store", inside), link("elsewhere", outside)
	t.Chdir(store)

	refused := []string{
		filepath.Join(store, "a.jsonl"),
		filepath.Join(inside, "new", "folder", "a.jsonl"),
		filepath.Join(home, "x", "..", "fold-store", "a.jsonl"),
		filepath.Join(toStore, "a.jsonl"),
		filepath.Join(intoStore, "new", "a.jsonl"),
		"a.jsonl",
	}
	if runtime.GOOS == "windows" {
		refused = append(refused, strings.ToUpper(filepath.Join(store, "a.jsonl")))
	}
	for _, target := range refused {
		if err := refuseTargetInStore(store, target); err == nil || !strings.Contains(err.Error(), "inside the store") {
			t.Errorf("%s: %v", target, err)
		}
	}
	// The store may be reached through a link itself.
	if err := refuseTargetInStore(toStore, filepath.Join(store, "a.jsonl")); err == nil {
		t.Error("a store behind a link was not recognized")
	}
	for _, target := range []string{
		filepath.Join(home, "a.jsonl"),
		filepath.Join(home, "new", "folder", "a.jsonl"),
		filepath.Join(outside, "a.jsonl"),
		filepath.Join(elsewhere, "new", "a.jsonl"),
		store + ".jsonl",
	} {
		if err := refuseTargetInStore(store, target); err != nil {
			t.Errorf("%s: %v", target, err)
		}
	}
}

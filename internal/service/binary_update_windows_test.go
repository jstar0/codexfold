package service

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestReplaceARunningBinary(t *testing.T) {
	root := t.TempDir()
	target, source := filepath.Join(root, "program.exe"), filepath.Join(root, "new.exe")
	program, err := os.ReadFile(filepath.Join(windowsSystemDirectory(), "ping.exe"))
	if err != nil {
		t.Fatal(err)
	}
	for path, data := range map[string][]byte{target: program, source: []byte("new")} {
		if err := os.WriteFile(path, data, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	running := exec.Command(target, "-n", "60", "127.0.0.1")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = running.Process.Kill(); _ = running.Wait() }()
	if err := replaceServiceBinary(source, target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "new" {
		t.Fatalf("target = %q, %v", data, err)
	}
	old, err := replacedBinaries(target)
	if err != nil || len(old) != 1 {
		t.Fatalf("moved aside = %v, %v", old, err)
	}

	// A replacement cut off halfway leaves no target. The old program returns.
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := recoverReplacedBinary(target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || !bytes.Equal(data, program) {
		t.Fatalf("the old program did not return: %v", err)
	}
}

func TestReplaceDeletesWhatWasMovedAsideBefore(t *testing.T) {
	root := t.TempDir()
	target, source := filepath.Join(root, "program.exe"), filepath.Join(root, "new.exe")
	for _, path := range []string{target, source, replacedPrefix(target) + "1"} {
		if err := os.WriteFile(path, []byte(path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := replaceServiceBinary(source, target); err != nil {
		t.Fatal(err)
	}
	if old, err := replacedBinaries(target); err != nil || len(old) != 0 {
		t.Fatalf("left behind = %v, %v", old, err)
	}
}

func TestRecoverDeletesOldProgramsOnceTheNewOneIsInPlace(t *testing.T) {
	target := filepath.Join(t.TempDir(), "program.exe")
	for _, path := range []string{target, replacedPrefix(target) + "1", replacedPrefix(target) + "2"} {
		if err := os.WriteFile(path, []byte(path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := recoverReplacedBinary(target); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != target {
		t.Fatalf("target = %q, %v", data, err)
	}
	if old, err := replacedBinaries(target); err != nil || len(old) != 0 {
		t.Fatalf("left behind = %v, %v", old, err)
	}
}

// Both programs change together, also when the one that supervises has just
// ended, and both return when the update is undone.
func TestUpdateReplacesBothPrograms(t *testing.T) {
	installed, archive := t.TempDir(), t.TempDir()
	write := func(folder, name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(folder, name), []byte(data), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	want := func(program, supervisor string) {
		t.Helper()
		for name, data := range map[string]string{"codexfold.exe": program, windowsSupervisorName: supervisor} {
			if got, err := os.ReadFile(filepath.Join(installed, name)); err != nil || string(got) != data {
				t.Fatalf("%s = %q, %v, want %q", name, got, err, data)
			}
		}
	}
	write(installed, "codexfold.exe", "old")
	write(installed, windowsSupervisorName, "old supervisor")
	write(archive, "codexfold.exe", "new")
	candidate, target := filepath.Join(archive, "codexfold.exe"), filepath.Join(installed, "codexfold.exe")
	if _, err := StageBinaryUpdate(candidate, target); err == nil {
		t.Fatal("an update without the second program was accepted")
	}
	write(archive, windowsSupervisorName, "new supervisor")
	for _, keep := range []bool{false, true} {
		update, err := StageBinaryUpdate(candidate, target)
		if err != nil {
			t.Fatal(err)
		}
		if !update.NeedsStoppedService() {
			t.Fatal("the running supervisor would be replaced")
		}
		busy, err := os.Open(filepath.Join(installed, windowsSupervisorName))
		if err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(200*time.Millisecond, func() { _ = busy.Close() })
		if err := update.Promote(); err != nil {
			t.Fatal(err)
		}
		want("new", "new supervisor")
		if !keep {
			if err := update.Rollback(); err != nil {
				t.Fatal(err)
			}
			want("old", "old supervisor")
		}
		if err := update.Commit(); err != nil {
			t.Fatal(err)
		}
		if entries, err := os.ReadDir(installed); err != nil || len(entries) != 2 {
			t.Fatalf("left behind: %v %v", entries, err)
		}
	}
}

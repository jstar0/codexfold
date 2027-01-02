package cli

import (
	"context"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/fskitproto"
	"github.com/jstar0/codexfold/internal/service"
)

func TestOtherCopiesOfTheAppLoseTheirRegistrationAndNothingElse(t *testing.T) {
	root := t.TempDir()
	installed, archived := filepath.Join(root, "Applications", "CodexFoldFSKit.app"), filepath.Join(root, "Archive 1", "CodexFoldFSKit.app")
	for _, app := range []string{installed, archived} {
		if err := os.MkdirAll(app, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(root, "link.app")
	if err := os.Symlink(installed, link); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(root, "Downloads", "CodexFoldFSKit.app")
	oldCopies, oldRegister := runFSKitOtherCopiesCommand, runFSKitLaunchServicesCommand
	t.Cleanup(func() { runFSKitOtherCopiesCommand, runFSKitLaunchServicesCommand = oldCopies, oldRegister })
	runFSKitOtherCopiesCommand = func(context.Context, string) ([]byte, error) {
		return []byte(strings.Join([]string{archived, link, installed, gone, "not a path", ""}, "\n")), nil
	}
	var commands []string
	runFSKitLaunchServicesCommand = func(_ context.Context, args ...string) ([]byte, error) {
		commands = append(commands, strings.Join(args, " "))
		return nil, nil
	}
	var notes []string
	event := func(message string) { notes = append(notes, message) }
	if err := selectFSKitExtension(t.Context(), installed, false, event); err != nil {
		t.Fatal(err)
	}
	if len(notes) != 2 || !strings.HasSuffix(notes[0], archived) || !strings.HasSuffix(notes[1], gone) {
		t.Fatalf("%q", notes)
	}
	want := []string{"-u " + archived, "-u " + gone}
	if !slices.Equal(commands, want) {
		t.Fatalf("%q", commands)
	}
	commands = nil
	if err := selectFSKitExtension(t.Context(), installed, true, event); err != nil {
		t.Fatal(err)
	}
	if want = append(want, "-f -R -trusted "+installed); !slices.Equal(commands, want) {
		t.Fatalf("%q", commands)
	}
	if _, err := os.Stat(archived); err != nil {
		t.Fatal(err)
	}
}

func TestBackendBehindTheSocketIsFoundAndEnded(t *testing.T) {
	resource, err := os.MkdirTemp("/tmp", "cf-repair-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(resource) })
	socket := filepath.Join(resource, "daemon.sock")
	descriptor, err := fskitproto.EncodeDescriptor(fskitproto.Descriptor{SocketPath: socket, Token: binary.BigEndian.AppendUint64(make([]byte, 24), 1), Generation: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(resource, fskitproto.DescriptorFilename), descriptor, 0o600); err != nil {
		t.Fatal(err)
	}
	repairs := newFSKitRepairs(resource, service.NativeFSKitMountType, func(string) {})
	if err := repairs.RestartBackend(t.Context()); err == nil {
		t.Fatal("ended a backend that has no socket yet")
	}
	backend := exec.Command("/usr/bin/nc", "-lU", socket)
	input, err := backend.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	if err := backend.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- backend.Wait() }()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(socket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("nothing listens")
		}
	}
	if err := repairs.RestartBackend(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the backend still runs")
	}
}

func TestLookupAndOpenFilesAreReadFromTheFolder(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := newFSKitRepairs(folder, service.NativeFSKitMountType, func(string) {}).Lookup(t.Context(), folder); err != nil {
		t.Fatal(err)
	}
	if err := newFSKitRepairs(folder, service.NativeFSKitMountType, func(string) {}).Lookup(t.Context(), filepath.Join(folder, "file")); err != nil {
		t.Fatal(err)
	}
	if open, err := openFileIn(t.Context(), folder); err != nil || open != "" {
		t.Fatalf("%q, %v", open, err)
	}
	// A shell that stands in the folder has nothing to lose.
	inside := filepath.Join(folder, "inside")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	shell := exec.Command("/bin/sleep", "60")
	shell.Dir = inside
	if err := shell.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shell.Process.Kill(); _ = shell.Wait() }()
	if open, err := openFileIn(t.Context(), folder); err != nil || open != "" {
		t.Fatalf("%q, %v", open, err)
	}
	path := filepath.Join(folder, "file")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if open, err := openFileIn(t.Context(), folder); err != nil || open != path {
		t.Fatalf("%q, %v", open, err)
	}
	// Below a plain file nothing can be looked up, as in a mount that is broken.
	if err := newFSKitRepairs(folder, service.NativeFSKitMountType, func(string) {}).Lookup(t.Context(), path); err == nil {
		t.Fatal("a broken folder counts as working")
	}
}

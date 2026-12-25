package cli

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/enroll"
	"golang.org/x/sys/unix"
)

func TestWriterProbeNeedsNoOtherProgram(t *testing.T) {
	t.Setenv("PATH", "")
	directory := t.TempDir()
	sessions := make([]codex.Session, 0, 3)
	for _, name := range []string{"idle", "read", "written"} {
		path := filepath.Join(directory, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, codex.Session{ID: name, RolloutPath: path})
	}
	reader, err := os.Open(sessions[1].RolloutPath)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	writer, err := os.OpenFile(sessions[2].RolloutPath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	writers, err := detectEnrollmentWriters(context.Background(), sessions)
	if err != nil {
		t.Fatal(err)
	}
	if len(writers) != 1 || !writers["written"] {
		t.Fatalf("writers = %v, want only the written file", writers)
	}
}

func TestEnrollmentPlanLeavesAFileWrittenOutsideTheMount(t *testing.T) {
	home, storeDir, nativeRoot, nativePath := nativeEnrollmentFixture(t, true)
	markCandidatesStable(t, home, nativeRoot, storeDir)
	writer, err := os.OpenFile(nativePath, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	oldMountProbe := mountHealthProbe
	mountHealthProbe = func(string) error { return nil }
	defer func() { mountHealthProbe = oldMountProbe }()
	allowEnrollmentNamespaceReadiness(t)
	flags := nativeEnrollmentFlags(home, storeDir, nativeRoot, 1)
	flags.canary = true
	plan, _, err := buildEnrollmentPlan(context.Background(), flags)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Selected) != 0 || len(plan.Decisions) != 1 || !slices.Contains(plan.Decisions[0].Reasons, enroll.ReasonWriterActive) {
		t.Fatalf("plan for a file that is being written = %#v", plan)
	}
}

func TestOpenForWriting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	expect := func(what string, want bool) {
		t.Helper()
		if got, err := openForWriting(path); err != nil || got != want {
			t.Fatalf("%s: open for writing = %t %v, want %t", what, got, err, want)
		}
	}
	expect("nobody", false)

	// The probe must not leave a lease behind: this open would be refused.
	file, err := unix.Open(path, unix.O_RDWR|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("open for writing right after the probe: %v", err)
	}
	expect("a writer", true)
	mapping, err := unix.Mmap(file, 0, 4096, unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Close(file); err != nil {
		t.Fatal(err)
	}
	expect("a mapping whose descriptor is closed", true)
	if err := unix.Munmap(mapping); err != nil {
		t.Fatal(err)
	}
	expect("nobody again", false)

	// ssh-agent, sd-pam and others hide their open files from their own user.
	hidden := exec.Command(os.Args[0], "-test.run=^TestHiddenWriterHelper$")
	hidden.Env = append(os.Environ(), "CODEXFOLD_HIDDEN_WRITER="+path)
	release, err := hidden.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	ready, err := hidden.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := hidden.Start(); err != nil {
		t.Fatal(err)
	}
	if line, err := bufio.NewReader(ready).ReadString('\n'); line != "ready\n" {
		t.Fatalf("hidden writer said %q: %v", line, err)
	}
	expect("a process that hides its open files", true)
	_ = release.Close()
	if err := hidden.Wait(); err != nil {
		t.Fatal(err)
	}
	expect("the hidden writer has ended", false)

	if got, err := openForWriting(path + "-missing"); err != nil || got {
		t.Fatalf("missing file: open for writing = %t %v", got, err)
	}
	// Where the kernel gives no answer, there must be none.
	if _, err := openForWriting(filepath.Dir(path)); err == nil {
		t.Fatal("no error for something that cannot have a lease")
	}
}

func TestHiddenWriterHelper(t *testing.T) {
	path := os.Getenv("CODEXFOLD_HIDDEN_WRITER")
	if path == "" {
		t.Skip("helper process")
	}
	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	_, _ = os.Stdout.WriteString("ready\n")
	_, _ = os.Stdin.Read(make([]byte, 1))
}

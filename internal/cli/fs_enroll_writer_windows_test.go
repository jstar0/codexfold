package cli

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/enroll"
)

func TestDetectEnrollmentWritersSeesOnlyWriters(t *testing.T) {
	root := t.TempDir()
	var sessions []codex.Session
	for id, flags := range map[string]int{"idle": -1, "read": os.O_RDONLY, "written": os.O_RDWR, "gone": -1} {
		path := filepath.Join(root, id)
		sessions = append(sessions, codex.Session{ID: id, RolloutPath: path})
		if id == "gone" {
			continue
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if flags < 0 {
			continue
		}
		file, err := os.OpenFile(path, flags, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
	}
	writers, err := detectEnrollmentWriters(t.Context(), sessions)
	if err != nil || len(writers) != 1 || !writers["written"] {
		t.Fatalf("writers = %v err=%v", writers, err)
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
	plan, _, err := buildEnrollmentPlan(t.Context(), flags)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Selected) != 0 || len(plan.Decisions) != 1 || !slices.Contains(plan.Decisions[0].Reasons, enroll.ReasonWriterActive) {
		t.Fatalf("plan for a file that is being written = %#v", plan)
	}
}

// Asking through the mount would make the daemon open the file, and it does not
// fold a file that is in use.
func TestNativeFileUsersStaysOutOfTheMount(t *testing.T) {
	users := nativeFileUsers("id", "visible", "native")
	if len(users) != 1 || users[0].RolloutPath != "native" {
		t.Fatalf("users = %+v, want only the native file", users)
	}
}

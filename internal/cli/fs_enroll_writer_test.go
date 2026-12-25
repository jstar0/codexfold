package cli

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/jstar0/codexfold/internal/codex"
	"github.com/jstar0/codexfold/internal/enroll"
)

func TestEnrollmentWriterProbeFailureFailsClosed(t *testing.T) {
	home, storeDir, _ := fsFixture(t, true)
	oldProbe := enrollmentWriterProbe
	defer func() { enrollmentWriterProbe = oldProbe }()
	enrollmentWriterProbe = func(context.Context, []codex.Session) (map[string]bool, error) {
		return nil, context.DeadlineExceeded
	}
	_, _, err := buildEnrollmentPlan(context.Background(), enrollmentFlags{
		codexHome: home, storeDir: storeDir, mountPoint: filepath.Join(home, "mount"),
		nativeRoot: filepath.Join(home, "fold-native"), canonicalNamespace: true, canary: true,
	})
	if err == nil {
		t.Fatal("writer probe failure did not stop enrollment planning")
	}
}

func TestEnrollmentPlanBlocksSessionReportedByNativeWriterProbe(t *testing.T) {
	home, storeDir, nativeRoot, nativePath := nativeEnrollmentFixture(t, true)
	key := markCandidatesStable(t, home, nativeRoot, storeDir)[nativePath]
	oldProbe := enrollmentWriterProbe
	defer func() { enrollmentWriterProbe = oldProbe }()
	enrollmentWriterProbe = func(context.Context, []codex.Session) (map[string]bool, error) {
		return map[string]bool{key: true}, nil
	}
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
	if len(plan.Selected) != 0 || len(plan.Decisions) != 1 {
		t.Fatalf("writer-active plan = %#v", plan)
	}
	found := false
	for _, reason := range plan.Decisions[0].Reasons {
		found = found || reason == enroll.ReasonWriterActive
	}
	if !found {
		t.Fatalf("writer-active reason missing: %#v", plan.Decisions[0])
	}
}

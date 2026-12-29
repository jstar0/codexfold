package cli

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/mountfs"
)

func TestHostedOriginalRestore(t *testing.T) {
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Getenv("GITHUB_ACTIONS") != "true" || os.Getenv("PROBE") == "" {
		t.Skip("throwaway hosted runner only")
	}
	for _, damage := range []string{"original", "appended", "cutover", "retry", "different", "short", "missing"} {
		if !t.Run(damage, func(t *testing.T) { hostedOriginalRestore(t, damage) }) {
			return
		}
	}
}
func hostedOriginalRestore(t *testing.T, damage string) {
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	home, err := os.MkdirTemp("", "original-")
	must(err)
	t.Setenv("CODEX_HOME", home)
	binary := os.Getenv("PROBE")
	cmd := func(args ...string) *exec.Cmd { return exec.CommandContext(ctx, binary, args...) }
	run := func(args ...string) string {
		t.Helper()
		out, err := cmd(args...).CombinedOutput()
		if err != nil {
			t.Fatalf("command %v failed: %v %s", args, err, out)
		}
		return string(out)
	}
	store := filepath.Join(home, "fold-store")
	mount := filepath.Join(home, "fold-fs")
	nativeRoot := filepath.Join(home, "fold-native")
	route := "/sessions/2026/01/generated.bin"
	mounted := filepath.Join(home, filepath.FromSlash(route[1:]))
	target := filepath.Join(nativeRoot, filepath.FromSlash(route[1:]))
	must(os.MkdirAll(filepath.Dir(mounted), 0700))
	must(os.MkdirAll(filepath.Join(home, "archived_sessions"), 0700))
	must(os.MkdirAll(filepath.Join(store, "fs"), 0700))
	seedPublishedPackForTest(t, home, store)
	original := bytes.Repeat([]byte("repetition\x00with more than one object\xff"), 42003)
	must(os.WriteFile(mounted, original, 0600))
	prior := []byte(nil)
	var child *exec.Cmd
	stop := func() {
		if child == nil {
			return
		}
		_ = child.Process.Kill()
		_ = child.Wait()
		child = nil
	}
	defer stop()
	start := func() {
		child = cmd("fs", "serve", "--apply", "--canonical-namespace", "--mount", mount, "--native-root", nativeRoot)
		child.Stdout = os.Stdout
		child.Stderr = os.Stderr
		must(child.Start())
		for until := time.Now().Add(40 * time.Second); time.Now().Before(until); time.Sleep(100 * time.Millisecond) {
			seen, err := os.ReadFile(filepath.Join(mount, ".codexfold-health"))
			if err == nil && bytes.HasPrefix(seen, []byte("codexfold-")) && !bytes.Equal(seen, prior) {
				prior = seen
				return
			}
		}
		t.Fatal("new mount identity not observed")
	}
	expect := func(path string, want []byte) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("MISMATCH %s got %d want %d err=%v", filepath.Base(path), len(got), len(want), err)
		}
	}
	start()
	run("fs", "namespace", "activate", "--apply")
	expect(mounted, original)
	info, err := os.Lstat(target)
	must(err)
	id, err := newEnrollmentID()
	must(err)
	result, err := submitEnrollment(ctx, store, enrollmentRequest{ID: id, Route: route, Observed: mountfs.NativeFileIdentity(info), CreatedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	must(err)
	if !result.Committed {
		t.Fatalf("not committed: %+v", result)
	}
	want := bytes.Clone(original)
	if damage != "original" {
		suffix := []byte("bytes written after publication\r\n\x00")
		f, err := os.OpenFile(mounted, os.O_WRONLY|os.O_APPEND, 0)
		must(err)
		_, err = f.Write(suffix)
		must(err)
		must(f.Sync())
		must(f.Close())
		want = append(want, suffix...)
	}
	expect(mounted, want)
	stop()
	state, err := managedState(store, id)
	must(err)
	if state.BackingPath != "" {
		t.Fatal("not exercising base+delta")
	}
	snapshot := state.NativeSnapshot.Path
	if snapshot != canonicalSnapshotPath(store, id) {
		t.Fatal("not the private retained file")
	}
	expect(snapshot, original)
	manifest, err := fold.LoadManifest(store, id)
	must(err)
	object := manifest.Parts[len(manifest.Parts)/2].Object.SHA256
	loose := fold.NewObjectStore(store).ObjectPath(object)
	if err := fold.ValidateCanonicalLooseObjectPath(store, loose, object); err != nil {
		t.Fatal(err)
	}
	// Only the generated data on this disposable runner is changed. Keep
	// the object outside the test store to simulate an older broken reference.
	must(os.Rename(loose, filepath.Join(home, "withheld-object")))
	fmt.Printf("HOSTED %s retained=%d visible=%d parts=%d injected missing reference\n", damage, len(original), len(want), len(manifest.Parts))
	switch damage {
	case "cutover":
		must(os.WriteFile(target, want, 0600))
	case "different":
		must(os.WriteFile(snapshot, bytes.Repeat([]byte("x"), len(original)), 0600))
	case "short":
		must(os.Truncate(snapshot, int64(len(original)-1)))
	case "missing":
		must(os.Rename(snapshot, filepath.Join(home, "withheld-original")))
	}
	start()
	if damage == "retry" {
		// A previous restore stopped after publication but the daemon
		// never restarted, so it still has the same mounted owner.
		info, err := os.Stat(mounted)
		must(err)
		if info.Size() != int64(len(want)) {
			t.Fatal("not the expected managed file before retry")
		}
		must(os.WriteFile(target, want, 0600))
	}
	out, err := cmd("fs", "restore-all", "--apply").CombinedOutput()
	fmt.Printf("RESTORE %s err=%v\n%s\n", damage, err, out)
	if damage == "cutover" {
		// DemoteIfShadowing must keep a file that appeared before the
		// first mount separate from the retained state, even if equal.
		if err == nil || !bytes.Contains(out, []byte("unresolved=1")) || !bytes.Contains(out, []byte("ready_to_deactivate=false")) {
			t.Fatal("expected an explicit route conflict")
		}
		routes, err := mountfs.ManagedNamespaceSnapshotFromStore(store)
		must(err)
		if routes.Unresolved[id].Reason != "a native file appeared at the route before it was mounted" {
			t.Fatalf("unexplained conflict: %+v", routes.Unresolved)
		}
		expect(target, want)
		expect(mounted, want)
		expect(snapshot, original)
		expect(state.DeltaPath, want[len(original):])
		fmt.Println("HOSTED explicit pre-mount conflict preserved both copies and later bytes")
		return
	}
	if damage == "different" || damage == "short" || damage == "missing" {
		if err == nil || !bytes.Contains(out, []byte("ready_to_deactivate=false")) || bytes.Contains(out, []byte("nothing was lost")) {
			t.Fatal("invalid original did not stop restoration")
		}
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatalf("unexpected native target %v", err)
		}
		expect(state.DeltaPath, want[len(original):])
		if _, err := os.Lstat(filepath.Join(store, "fs", "sessions", id, "state.json")); err != nil {
			t.Fatal(err)
		}
		fmt.Println("HOSTED refused unverified original and kept record and delta", damage)
		return
	}
	if err != nil || !strings.Contains(string(out), "ready_to_deactivate=true") {
		t.Fatal("not ready to deactivate")
	}
	expect(target, want)
	expect(mounted, want)
	stop()
	run("fs", "namespace", "deactivate", "--apply")
	ordinary, err := os.Lstat(filepath.Join(home, "sessions"))
	must(err)
	if !ordinary.IsDir() || ordinary.Mode()&os.ModeSymlink != 0 {
		t.Fatal("not an ordinary directory")
	}
	expect(mounted, want)
	fmt.Println("HOSTED byte-for-byte native, mounted and deactivated", damage, len(want))
}

package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
)

// A service before #85 could publish a manifest that named an object
// available to the old reader but absent from the current pack and loose
// storage. Make that state after a real enrollment and a later append.
func TestRestoreAllAfterAnObjectWentMissing(t *testing.T) {
	for _, damage := range []string{"intact", "retry", "occupied", "short", "different", "missing"} {
		t.Run(damage, func(t *testing.T) {
			original := []byte("one original\x00file with opaque bytes\n")
			tail := []byte("and a later append\n")
			filesystem, home, store, route, native := daemonEnrollmentFixture(t, original)
			id := writeEnrollmentRequestForTest(t, store, route, native)
			if err := processEnrollmentRequests(t.Context(), filesystem, home, store); err != nil {
				t.Fatal(err)
			}
			if result := readEnrollmentResultForTest(t, store, id); !result.Committed {
				t.Fatalf("enrollment: %+v", result)
			}
			if err := filesystem.PublishRouteBackfill(map[string]string{id: route}, nil, true); err != nil {
				t.Fatal(err)
			}
			h, errno := filesystem.Open(route, os.O_RDWR)
			if errno != 0 {
				t.Fatal(errno)
			}
			n, errno := filesystem.Write(h, tail, int64(len(original)))
			if closeErr := filesystem.Release(h); errno != 0 || closeErr != 0 || n != len(tail) {
				t.Fatalf("append: %d, %v, close: %v", n, errno, closeErr)
			}
			want := append(bytes.Clone(original), tail...)
			if got := readMountedForTest(t, filesystem, route); !bytes.Equal(got, want) {
				t.Fatal("wrong bytes before restart")
			}
			if err := filesystem.CloseSessions(); err != nil {
				t.Fatal(err)
			}
			state, err := managedState(store, id)
			if err != nil {
				t.Fatal(err)
			}
			m, err := fold.LoadManifest(store, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(fold.NewObjectStore(store).ObjectPath(m.Parts[0].Object.SHA256)); err != nil {
				t.Fatal(err)
			}
			path := state.NativeSnapshot.Path
			if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
				t.Fatalf("retained original: %q, %v", got, err)
			}
			switch damage {
			case "retry":
				// A copy was written before the interruption. The managed
				// session has since grown and must keep the rest of the tail.
				err = os.WriteFile(native, want[:len(want)-1], 0600)
			case "occupied":
				err = os.WriteFile(native, bytes.Repeat([]byte("x"), len(want)), 0600)
			case "short":
				err = os.Truncate(path, int64(len(original)-1))
			case "different":
				err = os.WriteFile(path, bytes.Repeat([]byte("z"), len(original)), 0600)
			case "missing":
				err = os.Remove(path)
			}
			if err != nil {
				t.Fatal(err)
			}

			probe, run, patience, pause := mountHealthProbe, runEnrollmentCommand, restorePatience, restorePause
			t.Cleanup(func() {
				mountHealthProbe, runEnrollmentCommand, restorePatience, restorePause = probe, run, patience, pause
			})
			mountHealthProbe = func(string) error { return nil }
			restorePatience, restorePause = time.Millisecond, time.Millisecond
			runEnrollmentCommand = func(ctx context.Context, args []string) error {
				root := NewRootCommand()
				root.SetOut(io.Discard)
				root.SetErr(io.Discard)
				root.SetArgs(args)
				if err := root.ExecuteContext(ctx); err != nil {
					return err
				}
				if args[1] == "rollback" {
					return filesystem.ForgetManagedName(id)
				}
				return nil
			}
			var done <-chan error
			if damage == "intact" || damage == "retry" {
				mounted := filepath.Join(home, "fold-fs", filepath.FromSlash(route[1:]))
				if err := os.MkdirAll(filepath.Dir(mounted), 0700); err != nil {
					t.Fatal(err)
				}
				done = emulateCanonicalRetirement(store, id, mounted, native)
			}
			out := new(bytes.Buffer)
			cmd := newFSRestoreAllCommand()
			cmd.SetOut(out)
			cmd.SetErr(out)
			cmd.SetArgs([]string{"--apply", "--codex-home", home})
			err = cmd.ExecuteContext(t.Context())
			if done != nil {
				if retireErr := <-done; err != nil || retireErr != nil || !strings.Contains(out.String(), "ready_to_deactivate=true") {
					t.Fatalf("restore: %v, retirement: %v, output: %s", err, retireErr, out)
				}
				if data, err := os.ReadFile(native); err != nil || !bytes.Equal(data, want) {
					t.Fatalf("restored: %q, %v", data, err)
				}
				return
			}
			if err == nil || !strings.Contains(out.String(), "ready_to_deactivate=false") ||
				!strings.Contains(out.String(), "failed=1") || strings.Contains(out.String()+err.Error(), "nothing was lost") {
				t.Fatalf("unverified restore: %v, output: %s", err, out)
			}
			const keep = "Keep fold-store, fold-native and the session folders"
			if !strings.Contains(out.String(), keep+".") || !strings.Contains(err.Error(), keep) {
				t.Fatalf("missing recovery instructions in %q or %v", out.String(), err)
			}
			if damage == "occupied" {
				if data, err := os.ReadFile(native); err != nil || !bytes.Equal(data, bytes.Repeat([]byte("x"), len(want))) {
					t.Fatalf("overwrote another file: %q, %v", data, err)
				}
			} else if _, err := os.Lstat(native); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("published an unverified copy: %v", err)
			}
			if data, err := os.ReadFile(state.DeltaPath); err != nil || !bytes.Equal(data, tail) {
				t.Fatalf("lost the append: %q, %v", data, err)
			}
			if _, err := managedState(store, id); err != nil {
				t.Fatalf("lost the managed record: %v", err)
			}
		})
	}
}

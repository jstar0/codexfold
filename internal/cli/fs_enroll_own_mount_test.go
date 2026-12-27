package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jstar0/codexfold/internal/enroll"
	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/mountid"
	"github.com/jstar0/codexfold/internal/storage"
)

// The service must never go through its own mount: when it is killed meanwhile,
// it cannot end, and everybody who uses the mount hangs. Here only the service
// itself can answer; what the system finds at the mount is nothing.
func TestTheServiceChoosesFilesWithoutItsOwnMount(t *testing.T) {
	for _, tight := range []bool{false, true} {
		t.Run(fmt.Sprintf("tight=%t", tight), func(t *testing.T) {
			home, store, nativeRoot, nativePath := nativeEnrollmentFixture(t, true)
			mount := filepath.Join(home, "fold-fs")
			markCandidatesStable(t, home, nativeRoot, store)
			for _, top := range []string{"sessions", "archived_sessions"} {
				link := filepath.Join(home, top)
				if err := errors.Join(os.Remove(link), os.Symlink(filepath.Join(mount, top), link)); err != nil {
					t.Fatal(err)
				}
			}
			filesystem := mountfs.NewCanonical()
			filesystem.SetNativeRoot(nativeRoot)
			identity, err := mountid.New(strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			end, err := mountid.Serve(mountid.Own{
				MountPoint: mount,
				Identity:   func() ([]byte, error) { return []byte(identity), nil },
				Lstat: func(relative string) (os.FileInfo, error) {
					if _, errno := filesystem.Getattr("/" + filepath.ToSlash(relative)); errno != 0 {
						return nil, errno
					}
					return os.Lstat(filepath.Join(nativeRoot, relative))
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			defer end()
			previous := mountHealthProbe
			mountHealthProbe = func(path string) error {
				value, err := mountid.Read(path)
				return errors.Join(err, mountid.Validate(value))
			}
			defer func() { mountHealthProbe = previous }()

			flags := nativeEnrollmentFlags(home, store, nativeRoot, 1)
			flags.canary, flags.mountPoint = true, mount
			if tight {
				// So little that the file only fits by its exact price.
				info, err := os.Stat(nativePath)
				if err != nil {
					t.Fatal(err)
				}
				used, err := storage.Scan(t.Context(), storage.Options{StoreDir: store})
				if err != nil {
					t.Fatal(err)
				}
				limits := storage.DefaultLimits
				limits.FreeSpaceReserveBytes = 1
				limits.MaxPhysicalBytes = used.TotalPhysicalBytes + 5*(info.Size()+1<<20)/2
				policy := map[string]any{"version": 1, "limits": limits, "retention": storage.DefaultRetention}
				if err := writeJSONAtomically(filepath.Join(store, storage.PolicyFilename), policy); err != nil {
					t.Fatal(err)
				}
			}
			plan, _, err := buildEnrollmentPlan(t.Context(), flags)
			if err != nil {
				t.Fatal(err)
			}
			if len(plan.Selected) != 1 {
				t.Fatalf("selected nothing: %+v", plan.Decisions)
			}
			selected, _, err := enroll.Revalidate(t.Context(), plan, enroll.RevalidateOptions{
				IsManaged: func(context.Context, string) (bool, error) { return false, nil },
				Lstat:     lstatRollouts(home),
			})
			if err != nil || len(selected) != 1 {
				t.Fatalf("%d are still the same, %v", len(selected), err)
			}
			if _, err := os.Stat(enrollmentPricePath(store)); tight != (err == nil) {
				t.Fatalf("asked for the exact price: %v", err)
			}
		})
	}
}

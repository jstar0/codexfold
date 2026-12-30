package pack

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/storage"
)

type DoctorIssue struct {
	ObjectSHA256 string `json:"object_sha256,omitempty"`
	Message      string `json:"message"`
}

type DoctorResult struct {
	Generation            string        `json:"generation,omitempty"`
	ObjectCount           int64         `json:"object_count"`
	VerifiedCount         int64         `json:"verified_count"`
	ManifestCount         int           `json:"manifest_count"`
	VerifiedManifestCount int           `json:"verified_manifest_count"`
	IssueCount            int           `json:"issue_count"`
	Issues                []DoctorIssue `json:"issues,omitempty"`

	rebuilt map[string]storage.FileIdentity
}

// Err names the first fault so a failed background check can be investigated.
func (r DoctorResult) Err() error {
	if r.IssueCount == 0 {
		return nil
	}
	if len(r.Issues) == 0 {
		return fmt.Errorf("pack doctor reported %d issue(s) without details", r.IssueCount)
	}
	issue := r.Issues[0]
	if issue.ObjectSHA256 != "" {
		return fmt.Errorf("pack doctor reported %d issue(s): object %s: %s", r.IssueCount, issue.ObjectSHA256, issue.Message)
	}
	return fmt.Errorf("pack doctor reported %d issue(s): %s", r.IssueCount, issue.Message)
}

// Rebuilt reports whether this check has rebuilt the file that the manifest at
// path describes, and the manifest is still the same.
func (r DoctorResult) Rebuilt(path string) bool {
	checked, ok := r.rebuilt[path]
	if !ok {
		return false
	}
	now, err := storage.IdentifyFile(path)
	return err == nil && now == checked
}

func Doctor(ctx context.Context, storeDir string) (DoctorResult, error) {
	resolver, err := Open(storeDir, OpenOptions{CacheBytes: -1})
	if err != nil {
		bootstrap, bootstrapErr := IsBootstrapStore(storeDir)
		if bootstrapErr != nil {
			return DoctorResult{}, bootstrapErr
		}
		if bootstrap {
			return DoctorResult{}, nil
		}
		return DoctorResult{IssueCount: 1, Issues: []DoctorIssue{{Message: err.Error()}}}, nil
	}
	defer resolver.Close()
	result := DoctorResult{Generation: resolver.Generation(), ObjectCount: resolver.ObjectCount()}
	if err := verifyPackedObjects(ctx, resolver, &result); err != nil {
		return DoctorResult{}, err
	}
	if err := verifyPackedManifests(ctx, storeDir, resolver, &result); err != nil {
		return DoctorResult{}, err
	}
	result.IssueCount = len(result.Issues)
	return result, nil
}

// IsBootstrapStore reports whether the store has never committed fold data.
// A transparent filesystem must be able to mount native passthrough before the
// first session is folded, but partial objects or pack generations are never a
// valid substitute for a committed CURRENT generation.
func IsBootstrapStore(storeDir string) (bool, error) {
	for _, root := range []string{"manifests", "objects", "packs"} {
		entries, err := os.ReadDir(filepath.Join(filepath.Clean(storeDir), root))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		if len(entries) != 0 {
			return false, nil
		}
	}
	return true, nil
}

// verifyPackedObjects reads every object back, a batch at a time.
func verifyPackedObjects(ctx context.Context, resolver *Resolver, result *DoctorResult) error {
	type batch struct {
		objects []Object
		issues  []DoctorIssue
	}
	batches := func(hand func(batch) error) error {
		for position := int64(0); position < resolver.ObjectCount(); {
			next := batch{objects: make([]Object, 0, 256)}
			for len(next.objects) < 256 && position < resolver.ObjectCount() {
				object, err := resolver.objectAt(position)
				position++
				if err != nil {
					next.issues = append(next.issues, DoctorIssue{Message: err.Error()})
					continue
				}
				next.objects = append(next.objects, object)
			}
			if err := hand(next); err != nil {
				return err
			}
		}
		return nil
	}
	var mu sync.Mutex // guards result
	err := fold.SeveralAtOnce(ctx, batches, func(ctx context.Context, batch batch) error {
		// A bounded physical-order window reduces pack switches without a
		// corpus-sized object map or reordering a session's reconstruction.
		sortByPackOffset(batch.objects)
		buffer := make([]byte, 128<<10)
		var verified int64
		for _, object := range batch.objects {
			if err := verifyObject(ctx, resolver, object, buffer); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				batch.issues = append(batch.issues, DoctorIssue{ObjectSHA256: object.SHA256, Message: err.Error()})
				continue
			}
			verified++
		}
		mu.Lock()
		defer mu.Unlock()
		result.VerifiedCount += verified
		result.Issues = append(result.Issues, batch.issues...)
		return nil
	})
	sortIssues(result.Issues)
	return err
}

// verifyPackedManifests rebuilds every file from the packs alone.
func verifyPackedManifests(ctx context.Context, storeDir string, resolver *Resolver, result *DoctorResult) error {
	result.rebuilt = make(map[string]storage.FileIdentity)
	var issues []DoctorIssue
	var mu sync.Mutex // guards result and issues
	paths := func(hand func(string) error) error { return fold.WalkManifestPaths(storeDir, hand) }
	err := fold.SeveralAtOnce(ctx, paths, func(ctx context.Context, path string) error {
		proven, err := proveManifest(ctx, resolver, path)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		result.ManifestCount++
		if err != nil {
			issues = append(issues, DoctorIssue{Message: fmt.Sprintf("manifest %s: %v", path, err)})
			return nil
		}
		result.VerifiedManifestCount++
		result.rebuilt[path] = proven.Identity
		return nil
	})
	sortIssues(issues)
	result.Issues = append(result.Issues, issues...)
	return err
}

func sortIssues(issues []DoctorIssue) {
	slices.SortFunc(issues, func(a, b DoctorIssue) int {
		return cmp.Or(strings.Compare(a.ObjectSHA256, b.ObjectSHA256), strings.Compare(a.Message, b.Message))
	})
}

func verifyGeneration(ctx context.Context, directory string) error {
	resolver, err := openGeneration(directory, 0, false)
	if err != nil {
		return err
	}
	defer resolver.Close()
	buffer := make([]byte, 128<<10)
	for position := int64(0); position < resolver.ObjectCount(); position++ {
		object, err := resolver.objectAt(position)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := verifyObject(ctx, resolver, object, buffer); err != nil {
			return fmt.Errorf("packed object %s verification failed: %w", object.SHA256, err)
		}
	}
	return nil
}

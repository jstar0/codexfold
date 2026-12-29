package fold

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jstar0/codexfold/internal/storage"
)

type DoctorIssue struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
	Error string `json:"error"`
}

type DoctorResult struct {
	StoreDir              string            `json:"store_dir"`
	ManifestCount         int               `json:"manifest_count"`
	VerifiedManifestCount int               `json:"verified_manifest_count"`
	ObjectReferenceCount  int               `json:"object_reference_count"`
	UniqueObjectCount     int               `json:"unique_object_count"`
	IssueCount            int               `json:"issue_count"`
	Issues                []DoctorIssue     `json:"issues"`
	Storage               storage.Inventory `json:"storage"`
	StorageLimits         storage.Limits    `json:"storage_limits"`
	AvailableBytes        int64             `json:"available_bytes"`
}

// Err names the first fault when a check stops a command or a folding cycle.
func (r DoctorResult) Err() error {
	if r.IssueCount == 0 {
		return nil
	}
	if len(r.Issues) == 0 {
		return fmt.Errorf("fold doctor reported %d issue(s) without details", r.IssueCount)
	}
	issue := r.Issues[0]
	return fmt.Errorf("fold doctor reported %d issue(s): %s: %s", r.IssueCount, issue.Path, issue.Error)
}

type loadedManifest struct {
	Path     string
	Manifest Manifest
}

type DoctorOptions struct {
	Reader ObjectReader
	// Rebuilt reports whether the file that the manifest at path describes was
	// already rebuilt through Reader and matched, so it is not read twice.
	Rebuilt func(path string) bool
}

func Doctor(ctx context.Context, storeDir string) (DoctorResult, error) {
	return DoctorWithOptions(ctx, storeDir, DoctorOptions{})
}

func DoctorWithOptions(ctx context.Context, storeDir string, options DoctorOptions) (DoctorResult, error) {
	result := DoctorResult{StoreDir: storeDir, Issues: make([]DoctorIssue, 0)}
	reader := openObjectReader(storeDir, options.Reader)
	unique, err := newDiskDigestSet()
	if err != nil {
		return DoctorResult{}, err
	}
	defer unique.Close()
	var mu sync.Mutex // guards result and unique
	check := func(ctx context.Context, path string) error {
		manifest, err := LoadManifestPath(path)
		if err == nil {
			mu.Lock()
			for _, part := range manifest.Parts {
				result.ObjectReferenceCount++
				if err := unique.Add(part.Object.SHA256); err != nil {
					mu.Unlock()
					return err
				}
			}
			mu.Unlock()
			if options.Rebuilt == nil || !options.Rebuilt(path) {
				err = verifyStoredManifest(ctx, reader, manifest)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		mu.Lock()
		defer mu.Unlock()
		result.ManifestCount++
		if err != nil {
			result.Issues = append(result.Issues, DoctorIssue{Scope: "manifest", Path: path, Error: err.Error()})
		} else {
			result.VerifiedManifestCount++
		}
		return nil
	}
	err = SeveralAtOnce(ctx, func(hand func(string) error) error { return walkManifestPaths(storeDir, hand) }, check)
	if err != nil {
		return DoctorResult{}, err
	}
	slices.SortFunc(result.Issues, func(a, b DoctorIssue) int { return strings.Compare(a.Path, b.Path) })
	uniqueCount, err := unique.Count(ctx)
	if err != nil {
		return DoctorResult{}, err
	}
	result.UniqueObjectCount = uniqueCount
	result.Storage, err = storage.Scan(ctx, storage.Options{StoreDir: storeDir, AllowMetadataIssues: true})
	if err != nil {
		result.Issues = append(result.Issues, DoctorIssue{Scope: "storage", Path: storeDir, Error: err.Error()})
	} else {
		for _, issue := range result.Storage.Issues {
			result.Issues = append(result.Issues, DoctorIssue{Scope: "storage", Path: storeDir, Error: issue})
		}
	}
	result.StorageLimits, err = storage.LoadLimits(storeDir)
	if err != nil {
		result.Issues = append(result.Issues, DoctorIssue{Scope: "storage-policy", Path: filepath.Join(storeDir, storage.PolicyFilename), Error: err.Error()})
	}
	result.AvailableBytes, err = storage.AvailableBytes(storeDir)
	if err != nil {
		result.Issues = append(result.Issues, DoctorIssue{Scope: "storage-space", Path: storeDir, Error: err.Error()})
	}
	result.IssueCount = len(result.Issues)
	return result, nil
}

// WalkManifestPaths visits every manifest file in the store.
func WalkManifestPaths(storeDir string, visit func(path string) error) error {
	return walkManifestPaths(storeDir, visit)
}

func walkManifestPaths(storeDir string, visit func(path string) error) error {
	manifestDir := filepath.Join(storeDir, "manifests")
	// Only a store without the directory has no manifests. A file that goes
	// missing later must not end the walk as if it were complete.
	if _, err := os.Lstat(manifestDir); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	err := filepath.WalkDir(manifestDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			return nil
		}
		return visit(path)
	})
	if err != nil {
		return fmt.Errorf("read manifest directory: %w", err)
	}
	return nil
}

func loadAllManifests(storeDir string) ([]loadedManifest, []DoctorIssue, error) {
	manifestDir := filepath.Join(storeDir, "manifests")
	manifests := make([]loadedManifest, 0)
	issues := make([]DoctorIssue, 0)
	err := filepath.WalkDir(manifestDir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			return nil
		}
		manifest, err := LoadManifestPath(path)
		if err != nil {
			issues = append(issues, DoctorIssue{Scope: "manifest", Path: path, Error: err.Error()})
			return nil
		}
		manifests = append(manifests, loadedManifest{Path: path, Manifest: manifest})
		return nil
	})
	if errors.Is(err, os.ErrNotExist) {
		return []loadedManifest{}, []DoctorIssue{}, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read manifest directory: %w", err)
	}
	return manifests, issues, nil
}

func walkObjectFiles(storeDir string, visit func(path string, info fs.FileInfo) error) error {
	objectDir := filepath.Join(storeDir, "objects")
	err := filepath.Walk(objectDir, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() && filepath.Ext(path) == ".zst" {
			return visit(path, info)
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

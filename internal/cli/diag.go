package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jstar0/codexfold/internal/fold"
	"github.com/jstar0/codexfold/internal/pack"
	"github.com/jstar0/codexfold/internal/storage"
)

var madeBy sync.Map

// diagnose says for every manifest that packed data alone cannot give back
// who made it, when, and whether its unpacked objects give the right bytes.
func diagnose(ctx context.Context, store string, cause error) error {
	if cause == nil {
		return nil
	}
	text := ""
	resolver, err := pack.Open(store, pack.OpenOptions{})
	if err != nil {
		return fmt.Errorf("%w DIAG[no pack: %v]", cause, err)
	}
	defer resolver.Close()
	both := fold.NewFallbackObjectReader(resolver, fold.NewObjectStore(store))
	current, _ := os.Stat(filepath.Join(store, "packs", "CURRENT"))
	checked := 0
	err = fold.WalkManifestPaths(store, func(path string) error {
		info, err := os.Stat(path)
		if err != nil {
			return nil
		}
		manifest, err := fold.LoadManifestPath(path)
		if err != nil {
			text += fmt.Sprintf(" DIAG[manifest cannot be read: %v]", err)
			return nil
		}
		checked++
		packed := fold.VerifyManifest(ctx, resolver, manifest)
		if packed == nil {
			return nil
		}
		complete := fold.VerifyManifest(ctx, both, manifest)
		who, _ := madeBy.Load(manifest.Session.ID)
		reason := packed.Error()
		if at := strings.LastIndex(reason, "object is not packed"); at >= 0 {
			reason = "object is not packed"
		}
		named := strings.Contains(cause.Error(), filepath.Base(path))
		text += fmt.Sprintf(" DIAG[made by %v, after the pack %v, packed only: %s, with unpacked objects: %v, named in the error %v]", who, info.ModTime().After(current.ModTime()), reason, complete, named)
		return nil
	})
	// The scan of the store once more, a moment later.
	time.Sleep(500 * time.Millisecond)
	again, scanErr := storage.Scan(ctx, storage.Options{StoreDir: store, AllowMetadataIssues: true})
	text += fmt.Sprintf(" DIAG[scan half a second later: issues %d, error %v]", again.IssueCount, scanErr != nil)
	if again.IssueCount != 0 || scanErr != nil {
		text += fmt.Sprintf(" STILL %v %v", again.Issues, scanErr)
	}
	return fmt.Errorf("%w%s DIAG[walk %v] CHECKED %d at %s", cause, text, err, checked, time.Now().Format("15:04:05.000"))
}

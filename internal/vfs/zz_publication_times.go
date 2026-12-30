// Temporary evidence for generated files on an isolated Windows runner only.
package vfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jstar0/codexfold/internal/replacefile"
)

var benchAfterCatalog func(string, SessionState)
var benchMismatch chan struct{}

func tracePublication(path string, before SessionState, data []byte, chain stateCheckpointChain, attempt int) {
	if benchMismatch != nil {
		select {
		case benchMismatch <- struct{}{}:
		default:
		}
	}
	if evidenceRoot() == "" {
		return
	}
	first := time.Now()
	next := chain.checkpoint.State
	kind := "other"
	if isNativeRetirement(before, next) {
		kind = "retire"
	} else if before.BackingPath == "" && next.BackingPath != "" {
		change := before
		change.Generation++
		change.BackingPath = filepath.Join(filepath.Dir(path), fmt.Sprintf("backing-%020d.jsonl", change.Generation))
		if change == next {
			kind = "cow"
		}
	}
	fmt.Fprintf(os.Stderr, "MISMATCH at=%d session=%s attempt=%d kind=%s old=%d next=%d will_retry=%t primary=%s catalog=%s\n", first.UnixNano(), before.SessionID, attempt, kind, before.Generation, next.Generation, attempt == 0 && kind == "retire", digestStateBytes(data), chain.catalog.StateSHA256)
	captureObserved(path, first, "observed", data)
	go func() {
		time.Sleep(time.Second)
		second := time.Now()
		current, raw, err := readSessionState(path)
		latest, e := loadCatalogStateCheckpoint(filepath.Dir(path), before.SessionID)
		agreed := err == nil && e == nil && digestStateBytes(raw) == latest.catalog.StateSHA256 && current == latest.checkpoint.State
		fmt.Fprintf(os.Stderr, "REVISIT at=%d second=%d session=%s kind=%s agreed=%t expected=%t primary_err=%v catalog_err=%v\n", first.UnixNano(), second.UnixNano(), before.SessionID, kind, agreed, current == next, err, e)
		captureObserved(path, first, "after-1s", raw)
	}()
}

func evidenceRoot() string {
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" || os.Getenv("GITHUB_ACTIONS") != "true" {
		return ""
	}
	return os.Getenv("BENCH_CAPTURE")
}

func recordWriterTimes(state SessionState, begin, checkpoint, catalog, primary time.Time, commitErr error) {
	root := evidenceRoot()
	if root == "" {
		return
	}
	file, err := os.OpenFile(filepath.Join(root, fmt.Sprintf("writes-%d.log", os.Getpid())), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err == nil {
		_, err = fmt.Fprintf(file, "id=%s generation=%d begin_ns=%d checkpoint_end_ns=%d catalog_end_ns=%d primary_end_ns=%d primary_error=%v\n", state.SessionID, state.Generation, begin.UnixNano(), checkpoint.UnixNano(), catalog.UnixNano(), primary.UnixNano(), commitErr)
		if e := file.Close(); err == nil {
			err = e
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=times err=%v\n", state.SessionID, err)
	}
}

func captureObserved(path string, when time.Time, phase string, raw []byte) {
	base := evidenceRoot()
	if base == "" {
		return
	}
	dir := filepath.Dir(path)
	id := filepath.Base(dir)
	out := filepath.Join(base, fmt.Sprintf("%s-%d-%d", id, os.Getpid(), when.UnixNano()), phase)
	if err := os.MkdirAll(out, 0700); err != nil {
		fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=save err=%v\n", id, err)
		return
	}
	save := func(name string, data []byte) {
		if err := os.WriteFile(filepath.Join(out, name), data, 0600); err != nil {
			fmt.Fprintf(os.Stderr, "UNPROVED id=%s kind=save err=%v\n", id, err)
		}
	}
	save("state-as-read.json", raw)
	names := []string{path, filepath.Join(dir, stateCatalogFilename), filepath.Join(dir, NativeRetirementFilename)}
	checkpoints := filepath.Join(dir, stateGenerationsDirectoryName)
	entries, listErr := os.ReadDir(checkpoints)
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, filepath.Join(checkpoints, e.Name()))
		}
	}
	var info strings.Builder
	fmt.Fprintf(&info, "observed_ns=%d capture_ns=%d list_err=%v\n", when.UnixNano(), time.Now().UnixNano(), listErr)
	for _, p := range names {
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			fmt.Fprintf(&info, "%s stat_err=%v\n", filepath.Base(p), err)
			continue
		}
		b, err := replacefile.Read(p)
		fmt.Fprintf(&info, "%s modified_ns=%d read_err=%v\n", filepath.Base(p), fi.ModTime().UnixNano(), err)
		if err == nil {
			save(filepath.Base(p), b)
		}
	}
	save("times.log", []byte(info.String()))
}

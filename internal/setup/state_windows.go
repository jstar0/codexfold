package setup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jstar0/codexfold/internal/nsroots"
	"github.com/jstar0/codexfold/internal/replacefile"
)

// What the setup has to know about the folders of Codex before it touches them.

// namespaceJournal is there while the session folders change places.
const namespaceJournal = ".codexfold-namespace.json"

// linked reports whether any session folder of Codex leads into the mount.
func (s *Setup) linked() bool {
	return slices.ContainsFunc(nsroots.Names(), func(name string) bool {
		target, err := os.Readlink(filepath.Join(s.home, name))
		return err == nil && strings.EqualFold(filepath.Clean(target), filepath.Join(s.home, "fold-fs", name))
	})
}

// interrupted reports whether moving the session folders was cut off.
func (s *Setup) interrupted() bool { return exists(filepath.Join(s.home, namespaceJournal)) }

// folded returns the names under which sessions are served from the store.
func (s *Setup) folded() (map[string]bool, error) {
	sessions := filepath.Join(s.home, "fold-store", "fs", "sessions")
	entries, err := os.ReadDir(sessions)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, entry := range entries {
		if exists(filepath.Join(sessions, entry.Name(), "state.json")) {
			names[entry.Name()] = true
		}
	}
	return names, nil
}

// onlyHere returns the sessions that exist nowhere but in the store. Those that
// CodexFold serves are not among them: they are written back. What is left are
// the ones somebody folded by command and had their originals deleted
// (codexfold fold --remove-source).
func (s *Setup) onlyHere() ([]string, error) {
	served, err := s.folded()
	if err != nil {
		return nil, err
	}
	manifests := filepath.Join(s.home, "fold-store", "manifests")
	entries, err := os.ReadDir(manifests)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var missing []string
	contents := map[string]int64{} // by the hash of what has to be found
	named := map[string][]string{}
	for _, entry := range entries {
		name, isManifest := strings.CutSuffix(entry.Name(), ".json")
		if !isManifest || strings.HasPrefix(name, ".") || served[name] {
			continue
		}
		data, err := replacefile.Read(filepath.Join(manifests, entry.Name()))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var manifest struct {
			Session struct {
				Path string `json:"rollout_path"`
			} `json:"session"`
			Source struct {
				Bytes int64  `json:"bytes"`
				Hash  string `json:"sha256"`
			} `json:"source"`
		}
		switch {
		case json.Unmarshal(data, &manifest) != nil || manifest.Session.Path == "" || manifest.Source.Hash == "":
			missing = append(missing, name) // nobody can tell
		case !isFile(manifest.Session.Path) && !isFile(manifest.Session.Path+".zst"): // Codex adds that when it compresses one
			contents[manifest.Source.Hash] = manifest.Source.Bytes
			named[manifest.Source.Hash] = append(named[manifest.Source.Hash], name)
		}
	}
	// It may have been renamed or archived, and gone on since.
	if err := s.findContents(contents); err != nil {
		return nil, err
	}
	for hash := range contents {
		missing = append(missing, named[hash]...)
	}
	slices.Sort(missing)
	return missing, nil
}

// findContents takes everything out of contents that one of the session files
// begins with.
func (s *Setup) findContents(contents map[string]int64) error {
	for _, name := range nsroots.Names() {
		if len(contents) == 0 {
			return nil
		}
		root := filepath.Join(s.home, name)
		if target, err := filepath.EvalSymlinks(root); err == nil {
			root = target
		}
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil || !entry.Type().IsRegular() {
				return err
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			for hash, size := range contents {
				if info.Size() < size {
					continue
				}
				same, err := beginsWith(path, size, hash)
				if err != nil {
					return err
				}
				if same {
					delete(contents, hash)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func beginsWith(path string, size int64, hash string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	sum := sha256.New()
	if _, err := io.CopyN(sum, file, size); err != nil {
		return false, err
	}
	return hex.EncodeToString(sum.Sum(nil)) == hash, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// nothingOnlyHere stops before a session would be deleted with the store.
func (s *Setup) nothingOnlyHere() error {
	missing, err := s.onlyHere()
	if err != nil {
		return err
	}
	if len(missing) != 0 {
		fmt.Fprintln(s.Log, "only in the store:", strings.Join(missing, " "))
		return Problem{s.Words.Text("onlyHere", len(missing), filepath.Join(s.folder, commandProgram), missing[0])}
	}
	return nil
}

// removeStore deletes the folded copies once every session is an ordinary file.
// It asks the folders, not what the steps before it said.
func (s *Setup) removeStore() error {
	if s.linked() || s.interrupted() {
		return errors.New("the session folders still lead into CodexFold")
	}
	if folded, err := s.folded(); err != nil || len(folded) != 0 {
		return errors.Join(err, fmt.Errorf("%d folded sessions are not written back, so fold-store stays", len(folded)))
	}
	if err := s.nothingOnlyHere(); err != nil {
		return err
	}
	native := filepath.Join(s.home, "fold-native")
	left := ""
	var folders []string
	err := filepath.WalkDir(native, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err == nil && !entry.IsDir() {
			left = path
			return fs.SkipAll
		}
		folders = append(folders, path)
		return err
	})
	if err != nil {
		return err
	}
	if left != "" {
		return fmt.Errorf("%s still holds a session, so it and fold-store stay", left)
	}
	// Only empty folders go, so a file that arrives now stays too.
	for _, folder := range slices.Backward(folders) {
		if err := os.Remove(folder); err != nil {
			return err
		}
	}
	return os.RemoveAll(filepath.Join(s.home, "fold-store"))
}

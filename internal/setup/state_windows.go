package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jstar0/codexfold/internal/nsroots"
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

// onlyInStore asks for the sessions that somebody folded by command and that
// have no ordinary file any more. Nothing writes those back.
func (s *Setup) onlyInStore(ctx context.Context) ([]string, error) {
	if !exists(filepath.Join(s.home, "fold-store")) {
		return nil, nil
	}
	output, err := s.output(ctx, filepath.Join(s.folder, commandProgram), "fs", "restore-all", "--json")
	var result struct {
		OnlyInStore []string `json:"only_in_store"`
	}
	if jsonErr := json.Unmarshal(output, &result); jsonErr != nil && err == nil {
		err = fmt.Errorf("ask for the sessions that are only in the store: %w", jsonErr)
	}
	return result.OnlyInStore, err
}

// mayDelete asks whether these sessions may be lost with the store, and returns
// a Problem that names them if not. Each one is only asked for once.
func (s *Setup) mayDelete(sessions []string) error {
	open := slices.DeleteFunc(slices.Clone(sessions), func(id string) bool { return slices.Contains(s.Deleted, id) })
	if len(open) == 0 {
		return nil
	}
	const shown = 8
	list := strings.Join(open[:min(len(open), shown)], "\n")
	if len(open) > shown {
		list += "\n…"
	}
	program := filepath.Join(s.folder, commandProgram)
	text := s.Words.Text("onlyInStore", len(open), list, program, open[0], program)
	if !s.UI.Ask(Page{Title: s.Words.Text("onlyInStoreTitle"), Text: text, Button: s.Words.Text("onlyInStoreDelete"), Trouble: true, Careful: true}) {
		return Problem{text}
	}
	fmt.Fprintln(s.Log, "may be deleted:", strings.Join(open, " "))
	s.Deleted = append(s.Deleted, open...)
	return nil
}

// removeStore deletes the folded copies once every session is an ordinary file.
// It asks the folders, not what the steps before it said.
func (s *Setup) removeStore(ctx context.Context) error {
	if s.linked() || s.interrupted() {
		return errors.New("the session folders still lead into CodexFold")
	}
	if folded, err := s.folded(); err != nil || len(folded) != 0 {
		return errors.Join(err, fmt.Errorf("%d folded sessions are not written back, so fold-store stays", len(folded)))
	}
	sessions, err := s.onlyInStore(ctx)
	if err != nil {
		return err
	}
	if err := s.mayDelete(sessions); err != nil {
		return err
	}
	native := filepath.Join(s.home, "fold-native")
	left := ""
	var folders []string
	err = filepath.WalkDir(native, func(path string, entry fs.DirEntry, err error) error {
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

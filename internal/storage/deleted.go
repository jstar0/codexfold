package storage

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

// SessionDeleted tells whether a managed session was deleted, so that its missing
// files are no fault. The record of a deletion is written before the folder of the
// session is moved away, and stays. A folder that is gone without one, or a file
// that is missing in a folder that is there, is still a fault.
func SessionDeleted(store, id string) bool {
	deleted, _ := sessionDeletion(store, id)
	return deleted
}

// sessionDeletion also returns where the manifest of the session was.
func sessionDeletion(store, id string) (deleted bool, manifest string) {
	if id == "" || id == "." || id == ".." || filepath.Base(id) != id {
		return false, ""
	}
	root, err := os.OpenRoot(store)
	if err != nil {
		return false, ""
	}
	defer root.Close()
	for _, folder := range []string{"fs", filepath.Join("fs", "sessions"), filepath.Join("fs", "deletions")} {
		if requirePlainGCDirectory(root, folder) != nil {
			return false, ""
		}
	}
	if _, err := root.Lstat(filepath.Join("fs", "sessions", id)); !errors.Is(err, os.ErrNotExist) {
		return false, ""
	}
	path := filepath.Join("fs", "deletions", id+".json")
	if info, err := root.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return false, ""
	}
	file, err := root.Open(path)
	if err != nil {
		return false, ""
	}
	defer file.Close()
	var record struct {
		Kind         string `json:"kind"`
		SessionID    string `json:"session_id"`
		ManifestPath string `json:"manifest_path"`
	}
	data, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil || json.Unmarshal(data, &record) != nil || record.Kind != "codexfold-managed-session-deletion" || record.SessionID != id {
		return false, ""
	}
	return true, record.ManifestPath
}

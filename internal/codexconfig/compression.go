// Package codexconfig changes the one setting of Codex that works against
// folding, and only when a person asks for it: Codex's own compression of old
// sessions. Every other byte of Codex's config.toml stays as it is.
package codexconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/jstar0/codexfold/internal/dirsync"
)

const (
	featuresTable  = "features"
	compressionKey = "local_thread_store_compression"
)

// Compression says what config.toml holds about Codex's own compression.
type Compression string

const (
	CompressionOn  Compression = "on"
	CompressionOff Compression = "off"
	// CompressionUnset leaves it to Codex, which may ask its server.
	CompressionUnset Compression = "unset"
)

// record is what was there before CodexFold changed it.
type record struct {
	Version    int         `json:"version"`
	Previous   Compression `json:"previous"`
	AddedTable bool        `json:"added_table,omitempty"`
}

func recordPath(store string) string { return filepath.Join(store, "codex-compression.json") }

// ReadCompression returns what the file says now.
func ReadCompression(home string) (Compression, error) {
	file, err := load(home)
	if err != nil {
		return "", err
	}
	state, _, err := find(file.data)
	return state, err
}

// CanChange reports whether the file may be replaced. It may not where a system
// manages its settings itself, such as NixOS.
func CanChange(home string) bool {
	file, err := load(home)
	return err == nil && writable(filepath.Dir(file.path))
}

// TurnCompressionOff writes the setting so that nothing but the person turns it
// on again, and remembers in store what was there. It reports whether the file
// changed.
func TurnCompressionOff(home, store string) (bool, error) {
	file, err := load(home)
	if err != nil {
		return false, err
	}
	previous, all, err := find(file.data)
	if err != nil || previous == CompressionOff {
		return false, err
	}
	next, addedTable, err := with(file.data, all, CompressionOff)
	if err != nil {
		return false, err
	}
	// The record comes first: without the change it does nothing.
	data, err := json.Marshal(record{Version: 1, Previous: previous, AddedTable: addedTable})
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(store, 0o700); err != nil {
		return false, err
	}
	if err := replace(recordPath(store), append(data, '\n'), 0o600, nil); err != nil {
		return false, err
	}
	return true, file.write(next, CompressionOff)
}

// RestoreCompression puts back what was there before TurnCompressionOff. A
// setting that somebody has changed since then, or that CodexFold never
// changed, stays.
func RestoreCompression(home, store string) (bool, error) {
	data, err := os.ReadFile(recordPath(store))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var before record
	if err := json.Unmarshal(data, &before); err != nil || before.Version != 1 {
		return false, fmt.Errorf("the record of Codex's compression setting cannot be read: %s", recordPath(store))
	}
	file, err := load(home)
	if err != nil {
		return false, err
	}
	state, all, err := find(file.data)
	if err != nil {
		return false, err
	}
	changed := state == CompressionOff
	if changed {
		next, _, err := with(file.data, all, before.Previous)
		if err != nil {
			return false, err
		}
		if before.AddedTable {
			next = withoutEmptyTable(next)
		}
		if err := file.write(next, before.Previous); err != nil {
			return false, err
		}
	}
	return changed, os.Remove(recordPath(store))
}

// TurnCompressionOn undoes TurnCompressionOff, or turns the compression on when
// somebody else had turned it off.
func TurnCompressionOn(home, store string) (bool, error) {
	if changed, err := RestoreCompression(home, store); changed || err != nil {
		return changed, err
	}
	file, err := load(home)
	if err != nil {
		return false, err
	}
	state, all, err := find(file.data)
	if err != nil || state != CompressionOff {
		return false, err
	}
	next, _, err := with(file.data, all, CompressionOn)
	if err != nil {
		return false, err
	}
	return true, file.write(next, CompressionOn)
}

func find(data []byte) (Compression, []statement, error) {
	all, err := statements(data)
	if err != nil {
		return "", nil, err
	}
	state := CompressionUnset
	for _, s := range all {
		if s.path[0] != featuresTable {
			continue
		}
		if s.list || len(s.path) == 1 && !s.table {
			return "", nil, fmt.Errorf("%w: features is not an ordinary table", errUnusual)
		}
		if !isCompression(s) {
			continue
		}
		if s.table || state != CompressionUnset {
			return "", nil, fmt.Errorf("%w: %s is there twice or is no switch", errUnusual, compressionKey)
		}
		switch string(data[s.valueStart:s.valueEnd]) {
		case "true":
			state = CompressionOn
		case "false":
			state = CompressionOff
		default:
			return "", nil, fmt.Errorf("%w: %s is neither true nor false", errUnusual, compressionKey)
		}
	}
	return state, all, nil
}

func isCompression(s statement) bool {
	return len(s.path) >= 2 && s.path[0] == featuresTable && s.path[1] == compressionKey
}

// with returns data with the setting changed, and whether that took a new table.
func with(data []byte, all []statement, want Compression) ([]byte, bool, error) {
	value := "false"
	if want == CompressionOn {
		value = "true"
	}
	if at := slices.IndexFunc(all, isCompression); at >= 0 {
		s := all[at]
		if want == CompressionUnset {
			return splice(data, s.start, s.end, ""), false, nil
		}
		return splice(data, s.valueStart, s.valueEnd, value), false, nil
	}
	if want == CompressionUnset {
		return data, false, nil
	}
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	line := compressionKey + " = " + value + newline
	for _, s := range all {
		if s.table && len(s.path) == 1 && s.path[0] == featuresTable {
			if s.end == len(data) && data[len(data)-1] != '\n' {
				line = newline + line
			}
			return splice(data, s.end, s.end, line), false, nil
		}
	}
	for _, s := range all {
		// features.something at the top: a table of that name would clash.
		if s.table {
			break
		}
		if s.path[0] == featuresTable {
			return splice(data, s.start, s.start, featuresTable+"."+line), false, nil
		}
	}
	gap := ""
	if len(data) > 0 {
		gap = newline
		if data[len(data)-1] != '\n' {
			gap += newline
		}
	}
	return splice(data, len(data), len(data), gap+"["+featuresTable+"]"+newline+line), true, nil
}

// withoutEmptyTable takes away the table that was added at the end of the file,
// unless somebody uses it now.
func withoutEmptyTable(data []byte) []byte {
	all, err := statements(data)
	if err != nil || len(all) == 0 {
		return data
	}
	last := all[len(all)-1]
	if !last.table || len(last.path) != 1 || last.path[0] != featuresTable || len(bytes.TrimSpace(data[last.end:])) != 0 {
		return data
	}
	start := last.start
	for _, blank := range []string{"\r\n", "\n"} {
		if bytes.HasSuffix(data[:start], []byte("\n"+blank)) {
			start -= len(blank)
			break
		}
	}
	return splice(data, start, last.end, "")
}

func splice(data []byte, start, end int, middle string) []byte {
	result := make([]byte, 0, len(data)-(end-start)+len(middle))
	return append(append(append(result, data[:start]...), middle...), data[end:]...)
}

// configFile is config.toml as it was read. A link to it stays a link.
type configFile struct {
	path string
	data []byte
	info os.FileInfo // nil when there is no file yet
}

func load(home string) (configFile, error) {
	path := filepath.Join(home, "config.toml")
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, os.ErrNotExist) {
		return configFile{}, err
	} else if _, err := os.Lstat(path); err == nil {
		return configFile{}, fmt.Errorf("%s is a link to a file that does not exist", path)
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return configFile{path: path}, nil
	}
	if err != nil {
		return configFile{}, err
	}
	if !info.Mode().IsRegular() {
		return configFile{}, fmt.Errorf("%s is not an ordinary file", path)
	}
	data, err := os.ReadFile(path)
	return configFile{path: path, data: data, info: info}, err
}

// write replaces the file unless anything but the setting would change, or
// somebody else has written to it since it was read.
func (f configFile) write(next []byte, want Compression) error {
	state, after, err := find(next)
	if err != nil {
		return err
	}
	_, before, err := find(f.data)
	if err != nil {
		return err
	}
	if state != want || !slices.Equal(others(f.data, before), others(next, after)) {
		return fmt.Errorf("%w: the change would touch more than one setting", errUnusual)
	}
	mode := os.FileMode(0o600)
	if f.info != nil {
		mode = f.info.Mode().Perm()
	}
	return replace(f.path, next, mode, func() error {
		data, err := os.ReadFile(f.path)
		if f.info == nil && errors.Is(err, os.ErrNotExist) || f.info != nil && err == nil && bytes.Equal(data, f.data) {
			return nil
		}
		return errors.Join(errors.New("Codex's config.toml changed at the same moment; nothing was written, try again"), err)
	})
}

// others is the file without the setting and without an empty features table.
func others(data []byte, all []statement) []string {
	var result []string
	for _, s := range all {
		if isCompression(s) || s.table && len(s.path) == 1 && s.path[0] == featuresTable {
			continue
		}
		result = append(result, fmt.Sprintf("%q %s", s.path, bytes.TrimSpace(data[s.start:s.end])))
	}
	return result
}

func replace(path string, data []byte, mode os.FileMode, check func() error) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, "."+filepath.Base(path)+".codexfold-")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	_, err = temporary.Write(data)
	err = errors.Join(err, temporary.Chmod(mode), temporary.Sync(), temporary.Close())
	if err == nil && check != nil {
		err = check()
	}
	if err != nil {
		return err
	}
	if err := os.Rename(temporary.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(directory)
	if err != nil {
		return err
	}
	defer parent.Close()
	return dirsync.Sync(parent)
}

package service

import (
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf16"
)

// WinFsp and its setting are for the whole computer, and so is the list of
// tasks. Everybody who uses CodexFold has a task there.

const windowsTaskPrefix = "com.codexfold."

// OthersUseCodexFold reports whether anybody but person has CodexFold on this
// computer. Only an administrator may look.
func OthersUseCodexFold(person string) (bool, error) {
	return othersUseCodexFold(filepath.Join(windowsSystemDirectory(), "Tasks"), person)
}

func othersUseCodexFold(tasks, person string) (bool, error) {
	entries, err := os.ReadDir(tasks)
	if err != nil {
		return false, fmt.Errorf("look for other people who use CodexFold: %w", err)
	}
	for _, entry := range entries {
		name := strings.ToLower(entry.Name())
		if entry.IsDir() || !strings.HasPrefix(name, windowsTaskPrefix) || strings.HasSuffix(name, strings.ToLower("-"+person)) {
			continue
		}
		if !taskIsLeftOver(filepath.Join(tasks, entry.Name())) {
			return true, nil
		}
	}
	return false, nil
}

// taskIsLeftOver reports that a task will only remove itself with the next logon
// of its owner, because CodexFold was turned off or its definition deleted. A
// task that cannot be read counts as one that is needed.
func taskIsLeftOver(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 2 || data[0] != 0xff || data[1] != 0xfe {
		return false
	}
	units := make([]uint16, 0, len(data)/2)
	for data = data[2:]; len(data) > 1; data = data[2:] {
		units = append(units, binary.LittleEndian.Uint16(data))
	}
	text := string(utf16.Decode(units))
	// The decoder only knows UTF-8, which this is by now.
	if end := strings.Index(text, "?>"); strings.HasPrefix(text, "<?xml") && end > 0 {
		text = text[end+2:]
	}
	var task struct {
		Arguments string `xml:"Actions>Exec>Arguments"`
	}
	if err := xml.Unmarshal([]byte(text), &task); err != nil {
		return false
	}
	path = strings.Trim(strings.TrimSpace(task.Arguments), `"`)
	if !filepath.IsAbs(path) {
		return false
	}
	definition, err := readWindowsDefinition(path)
	return errors.Is(err, os.ErrNotExist) || err == nil && retired(definition)
}

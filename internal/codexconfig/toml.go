package codexconfig

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// errUnusual means that the file says the same thing in a way this package does
// not change. It is left as it is.
var errUnusual = errors.New("Codex's config.toml is written in a way CodexFold does not change")

// statement is one key or one table header of a TOML file.
type statement struct {
	path       []string // with the table it is in
	table      bool
	list       bool // [[table]], or a key inside one
	start, end int  // the whole lines, with their line ends
	valueStart int
	valueEnd   int
}

// statements finds every key and table header. It only needs to know where
// strings, lists and comments end, and refuses what it does not understand.
func statements(text []byte) ([]statement, error) {
	var result []statement
	var table []string
	list := false
	at := 0
	if bytes.HasPrefix(text, []byte("\ufeff")) {
		at = 3
	}
	for at < len(text) {
		start := at
		at = skipBlank(text, at)
		if at == len(text) {
			break
		}
		if text[at] == '\n' || text[at] == '\r' || text[at] == '#' {
			at = nextLine(text, at)
			continue
		}
		found := statement{start: start}
		if text[at] == '[' {
			found.table = true
			at++
			if at < len(text) && text[at] == '[' {
				found.list = true
				at++
			}
			path, next, err := keyPath(text, at)
			if err != nil {
				return nil, err
			}
			for closing := 0; closing < 1 || found.list && closing < 2; closing++ {
				if next >= len(text) || text[next] != ']' {
					return nil, fmt.Errorf("%w: a table name does not end", errUnusual)
				}
				next++
			}
			table, list, found.path, at = path, found.list, path, next
		} else {
			path, next, err := keyPath(text, at)
			if err != nil {
				return nil, err
			}
			if next >= len(text) || text[next] != '=' {
				return nil, fmt.Errorf("%w: a name has no value", errUnusual)
			}
			found.list = list
			found.path = append(slices.Clone(table), path...)
			found.valueStart = skipBlank(text, next+1)
			if found.valueEnd, err = valueEnd(text, found.valueStart); err != nil {
				return nil, err
			}
			at = found.valueEnd
		}
		at = skipBlank(text, at)
		if at < len(text) && !strings.ContainsRune("\r\n#", rune(text[at])) {
			return nil, fmt.Errorf("%w: something follows a value", errUnusual)
		}
		at = nextLine(text, at)
		found.end = at
		result = append(result, found)
	}
	return result, nil
}

func skipBlank(text []byte, at int) int {
	for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
		at++
	}
	return at
}

func nextLine(text []byte, at int) int {
	if end := bytes.IndexByte(text[at:], '\n'); end >= 0 {
		return at + end + 1
	}
	return len(text)
}

// keyPath reads a.b."c" and returns where it ends, after any blanks.
func keyPath(text []byte, at int) ([]string, int, error) {
	var path []string
	for {
		at = skipBlank(text, at)
		start := at
		if at < len(text) && (text[at] == '"' || text[at] == '\'') {
			end, err := stringEnd(text, at)
			if err != nil {
				return nil, 0, err
			}
			path, at = append(path, string(text[at+1:end-1])), end
		} else {
			for at < len(text) && (text[at] == '_' || text[at] == '-' || text[at] >= '0' && text[at] <= '9' || text[at]|0x20 >= 'a' && text[at]|0x20 <= 'z') {
				at++
			}
			if at == start {
				return nil, 0, fmt.Errorf("%w: a name is missing", errUnusual)
			}
			path = append(path, string(text[start:at]))
		}
		at = skipBlank(text, at)
		if at >= len(text) || text[at] != '.' {
			return path, at, nil
		}
		at++
	}
}

// stringEnd returns the place after the string that begins at.
func stringEnd(text []byte, at int) (int, error) {
	quote := text[at]
	long := bytes.HasPrefix(text[at:], bytes.Repeat([]byte{quote}, 3))
	if long {
		at += 3
	} else {
		at++
	}
	for at < len(text) {
		switch {
		case text[at] == '\\' && quote == '"':
			at += 2
			continue
		case text[at] == quote && !long:
			return at + 1, nil
		case text[at] == quote && bytes.HasPrefix(text[at:], bytes.Repeat([]byte{quote}, 3)):
			at += 3
			// Up to two more quotes belong to the string itself.
			for extra := 0; extra < 2 && at < len(text) && text[at] == quote; extra++ {
				at++
			}
			return at, nil
		case text[at] == '\n' && !long:
			return 0, fmt.Errorf("%w: a string does not end", errUnusual)
		}
		at++
	}
	return 0, fmt.Errorf("%w: a string does not end", errUnusual)
}

// valueEnd returns the place after the value that begins at.
func valueEnd(text []byte, at int) (int, error) {
	start, depth, end := at, 0, at
	for at < len(text) {
		switch c := text[at]; {
		case c == '"' || c == '\'':
			next, err := stringEnd(text, at)
			if err != nil {
				return 0, err
			}
			at, end = next, next
			continue
		case c == '[' || c == '{':
			depth++
		case c == ']' || c == '}':
			depth--
		case c == '#':
			if depth == 0 {
				return finishValue(start, end)
			}
			at = nextLine(text, at)
			continue
		case c == '\n' || c == '\r':
			if depth == 0 {
				return finishValue(start, end)
			}
		}
		at++
		if !strings.ContainsRune(" \t\r\n", rune(text[at-1])) {
			end = at
		}
	}
	if depth != 0 {
		return 0, fmt.Errorf("%w: a list does not end", errUnusual)
	}
	return finishValue(start, end)
}

func finishValue(start, end int) (int, error) {
	if start == end {
		return 0, fmt.Errorf("%w: a name has no value", errUnusual)
	}
	return end, nil
}

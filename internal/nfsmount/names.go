package nfsmount

import (
	"bufio"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// handleBytes is the length of a file handle: which table it is from, and the
// number of the file in it.
const handleBytes = 16

// rootID is the number of the mounted folder itself.
const rootID = 1

// names gives every file a number that stays when the file is renamed and that
// no other file ever gets. macOS keeps the number of an open file, and goes on
// with it when a new service answers. So the table is also in a file. It only
// has to outlive the service, not the computer: without the computer the mount is
// gone as well.
type names struct {
	mu     sync.Mutex
	table  uint64
	next   uint64
	byPath map[string]uint64
	byID   map[uint64]string
	file   *os.File
	err    error // why the last change could not be written down
}

// openNames goes on with the table at path, or begins a new one.
func openNames(path string) (*names, error) {
	n := &names{next: rootID + 1, byPath: map[string]uint64{"/": rootID}, byID: map[uint64]string{rootID: "/"}}
	if err := n.load(path); err != nil {
		return nil, err
	}
	if n.table == 0 {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, err
		}
		n.table = binary.BigEndian.Uint64(random[:]) | 1
	}
	// Written again without what is gone.
	temporary := path + ".tmp"
	file, err := os.OpenFile(temporary, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("write down the numbers of files: %w", err)
	}
	out := bufio.NewWriter(file)
	fmt.Fprintf(out, "codexfold-names-v1 %d %d\n", n.table, n.next)
	for id, name := range n.byID {
		if id != rootID {
			_, _ = out.WriteString(nameLine(id, name))
		}
	}
	if err := errors.Join(out.Flush(), os.Rename(temporary, path)); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("write down the numbers of files: %w", err)
	}
	n.file = file
	return n, nil
}

func nameLine(id uint64, name string) string {
	return strconv.FormatUint(id, 10) + " " + strconv.Quote(name) + "\n"
}

func (n *names) load(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the numbers of files: %w", err)
	}
	lines := strings.SplitAfter(string(data), "\n")
	var table, next uint64
	if count, _ := fmt.Sscanf(lines[0], "codexfold-names-v1 %d %d\n", &table, &next); count != 2 || table == 0 || next <= rootID {
		return nil // Not one of ours. Whoever had a file open gets an error.
	}
	n.table, n.next = table, next
	for _, line := range lines[1:] {
		number, quoted, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
		id, idErr := strconv.ParseUint(number, 10, 64)
		name, nameErr := strconv.Unquote(quoted)
		if !strings.HasSuffix(line, "\n") || idErr != nil || nameErr != nil || id <= rootID {
			continue // The last line may be cut off.
		}
		n.next = max(n.next, id+1)
		n.set(id, name)
	}
	return nil
}

// set makes name the place of id, in memory. An empty name forgets id.
func (n *names) set(id uint64, name string) {
	if old, known := n.byID[id]; known && n.byPath[old] == id {
		delete(n.byPath, old)
	}
	if name == "" {
		delete(n.byID, id)
		return
	}
	if before, taken := n.byPath[name]; taken {
		delete(n.byID, before)
	}
	n.byID[id], n.byPath[name] = name, id
}

func (n *names) change(id uint64, name string) {
	n.set(id, name)
	if _, err := n.file.WriteString(nameLine(id, name)); err != nil {
		n.err = err
	}
}

// id returns the number of the file at name, which gets one if it has none.
func (n *names) id(name string) uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	if id, known := n.byPath[name]; known {
		return id
	}
	id := n.next
	n.next++
	n.change(id, name)
	return id
}

// known returns the number of the file at name, or 0 if it has none.
func (n *names) known(name string) uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.byPath[name]
}

// path returns where file id is now.
func (n *names) path(id uint64) (string, bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	name, known := n.byID[id]
	return name, known
}

// renamed records that the file at old is now at name, in the place of any other.
// What is in a folder moves along with it.
func (n *names) renamed(old, name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, inside := range maps.Clone(n.byID) {
		if rest, found := strings.CutPrefix(inside, old+"/"); found {
			n.change(id, name+"/"+rest)
		}
	}
	if id, known := n.byPath[old]; known {
		n.change(id, name)
	} else if id, known := n.byPath[name]; known {
		n.change(id, "")
	}
}

func (n *names) removed(name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if id, known := n.byPath[name]; known && id != rootID {
		n.change(id, "")
	}
}

func (n *names) handle(id uint64) []byte {
	handle := make([]byte, 0, handleBytes)
	handle = binary.BigEndian.AppendUint64(handle, n.table)
	return binary.BigEndian.AppendUint64(handle, id)
}

// find returns the file that a handle stands for.
func (n *names) find(handle []byte) (id uint64, path string, ok bool) {
	if len(handle) != handleBytes || binary.BigEndian.Uint64(handle) != n.table {
		return 0, "", false
	}
	id = binary.BigEndian.Uint64(handle[8:])
	path, ok = n.path(id)
	return id, path, ok
}

func (n *names) close() error { return n.file.Close() }

// forgetNames removes the table. Only while nothing is mounted.
func forgetNames(path string) error {
	if err := os.Remove(filepath.Clean(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

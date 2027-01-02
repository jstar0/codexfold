package nfsmount

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// handleBytes is the length of a file handle: which table it is from, and the
// number of the file in it.
const handleBytes = 16

// rootID is the number of the mounted folder itself.
const rootID = 1

// rewriteWait is how long the table goes without a file after it could not be written.
var rewriteWait = 5 * time.Second

// names gives every file a number that stays when the file is renamed and that
// no other file ever gets. macOS keeps the number of an open file, and goes on
// with it when a new service answers. So the table is also in a file. It only
// has to outlive the service, not the computer: without the computer the mount is
// gone as well.
//
// A table that lacks a change would lead a program to another file. So when a
// change cannot be written down, for example on a full disk, the whole file goes.
// A program that has a file open then gets an error after the service restarts.
//
// It also keeps the last replies to requests that change a folder. macOS sends a
// request again when the service ended before it got the reply.
type names struct {
	mu     sync.Mutex
	table  uint64
	byPath map[string]uint64
	byID   map[uint64]string
	moving []uint64 // the files that are being renamed or deleted

	answers map[uint32]*answer
	order   []uint32 // the requests in answers, the oldest first

	kept   string // where the table is kept
	record func(string)
	file   *os.File  // nil while there is none
	lines  int       // how many the file has
	retry  time.Time // when to try again to write it
}

// maxAnswers is far more than are on their way at once.
const maxAnswers = 256

type answer struct {
	reply []byte
	done  chan struct{} // closed when there is a reply; nil if the service ended before
}

// openNames goes on with the table at path, or begins a new one.
func openNames(path string, record func(string)) (*names, error) {
	n := &names{
		kept: path, record: record, answers: make(map[uint32]*answer),
		byPath: map[string]uint64{"/": rootID}, byID: map[uint64]string{rootID: "/"},
	}
	complete, err := n.load()
	if err != nil {
		return nil, err
	}
	if n.table == 0 {
		n.table = rand.Uint64() | 1
		return n, n.rewrite()
	}
	n.file, err = os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		err = n.file.Truncate(complete) // the last line may be cut off
	}
	if err != nil {
		return n, n.rewrite()
	}
	return n, nil
}

func newTable(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY|os.O_APPEND, 0o600)
}

var createTable = newTable

// write writes the whole table to path.
func (n *names) write(path string) (*os.File, error) {
	file, err := createTable(path)
	if err != nil {
		return nil, err
	}
	out := bufio.NewWriter(file)
	fmt.Fprintf(out, "codexfold-names-v1 %d\n", n.table)
	for id, name := range n.byID {
		if id != rootID && !slices.Contains(n.moving, id) {
			_, _ = out.WriteString(nameLine(id, name))
		}
	}
	for _, id := range n.order {
		_, _ = out.WriteString(answerLine(id, n.answers[id].reply))
	}
	if err := out.Flush(); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}

// shorten writes the file again without what is out of date. If there is no room,
// the old one does as well.
func (n *names) shorten() {
	n.lines = 0 // try again after as many more
	file, err := n.write(n.kept + ".tmp")
	if err != nil {
		_ = os.Remove(n.kept + ".tmp")
		return
	}
	if err := os.Rename(n.kept+".tmp", n.kept); err != nil {
		_ = file.Close()
		_ = os.Remove(n.kept + ".tmp")
		return
	}
	_ = n.file.Close()
	n.file = file
}

// add writes one line.
func (n *names) add(line string) {
	if n.file != nil {
		if n.lines > 2*(len(n.byID)+maxAnswers)+1000 {
			n.shorten()
		}
		if _, err := n.file.WriteString(line); err == nil {
			n.lines++
			return
		}
	}
	if err := n.rewrite(); err != nil {
		n.record(fmt.Sprintf("the numbers of files are wrong and cannot be taken away: %v", err))
	}
}

// rewrite takes the file away and writes it anew, if there is room. It fails only
// when a file that lacks something stays.
func (n *names) rewrite() error {
	if n.file != nil {
		_ = n.file.Close()
		n.file = nil
	}
	if time.Now().Before(n.retry) {
		return nil
	}
	n.retry = time.Now().Add(rewriteWait)
	if err := forgetNames(n.kept); err != nil {
		return err
	}
	file, err := n.write(n.kept)
	if err != nil {
		return forgetNames(n.kept)
	}
	n.file, n.retry = file, time.Time{}
	return nil
}

func nameLine(id uint64, name string) string {
	return strconv.FormatUint(id, 10) + " " + strconv.Quote(name) + "\n"
}

func answerLine(id uint32, reply []byte) string { return fmt.Sprintf("reply %d %x\n", id, reply) }

// load reads the table. It returns where its last complete line ends.
func (n *names) load() (complete int64, err error) {
	data, err := os.ReadFile(n.kept)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("read the numbers of files: %w", err)
	}
	data = data[:bytes.LastIndexByte(data, '\n')+1]
	first, rest, _ := strings.Cut(string(data), "\n")
	table, err := strconv.ParseUint(strings.TrimPrefix(first, "codexfold-names-v1 "), 10, 64)
	if err != nil || table == 0 {
		return 0, nil // Not one of ours. Whoever had a file open gets an error.
	}
	for line := range strings.Lines(rest) {
		line = strings.TrimSuffix(line, "\n")
		if reply, found := strings.CutPrefix(line, "reply "); found {
			number, text, _ := strings.Cut(reply, " ")
			id, idErr := strconv.ParseUint(number, 10, 32)
			content, err := hex.DecodeString(text)
			if idErr != nil || err != nil {
				return 0, nil // as above
			}
			earlier := n.answer(uint32(id))
			if len(content) != 0 {
				earlier.reply, earlier.done = content, make(chan struct{})
				close(earlier.done)
			}
		} else {
			number, quoted, _ := strings.Cut(line, " ")
			id, idErr := strconv.ParseUint(number, 10, 64)
			name, nameErr := strconv.Unquote(quoted)
			if idErr != nil || nameErr != nil || id <= rootID {
				return 0, nil
			}
			n.set(id, name)
		}
		n.lines++
	}
	n.table = table
	return int64(len(data)), nil
}

// answer returns the entry of request id, a new one if it has none.
func (n *names) answer(id uint32) *answer {
	if earlier := n.answers[id]; earlier != nil {
		return earlier
	}
	if len(n.order) == maxAnswers {
		delete(n.answers, n.order[0])
		n.order = slices.Delete(n.order, 0, 1)
	}
	n.order = append(n.order, id)
	n.answers[id] = &answer{}
	return n.answers[id]
}

// begin comes before request id changes something. If the request was answered
// before, begin returns that reply and nothing may be changed. If the service ended
// while it worked on the request, again is true.
func (n *names) begin(id uint32) (reply []byte, again bool) {
	n.mu.Lock()
	_, again = n.answers[id]
	request := n.answer(id)
	if request.done != nil {
		n.mu.Unlock()
		<-request.done
		return bytes.Clone(request.reply), false
	}
	defer n.mu.Unlock()
	request.done = make(chan struct{})
	n.add(answerLine(id, nil))
	return nil, again
}

// end keeps the reply to request id.
func (n *names) end(id uint32, reply []byte) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if request := n.answers[id]; request != nil {
		request.reply = bytes.Clone(reply)
		close(request.done)
		n.add(answerLine(id, reply))
	}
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
	n.add(nameLine(id, name))
}

// uncertain writes down that nobody knows where the files at these paths are,
// until the returned function is called. One caller at a time. It is for the time in which they are
// renamed or deleted: if the service ends in the middle of it, a program that has
// one of them open gets an error, and not what is at its old place.
func (n *names) uncertain(paths ...string) (settled func()) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, name := range n.byID {
		if id != rootID && slices.ContainsFunc(paths, func(path string) bool {
			return name == path || strings.HasPrefix(name, path+"/")
		}) {
			n.moving = append(n.moving, id)
		}
	}
	for _, id := range n.moving {
		n.add(nameLine(id, ""))
	}
	return func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		ids := n.moving
		n.moving = nil
		for _, id := range ids {
			if name := n.byID[id]; name != "" {
				n.add(nameLine(id, name))
			}
		}
	}
}

// id returns the number of the file at name, which gets one if it has none.
func (n *names) id(name string) uint64 {
	n.mu.Lock()
	defer n.mu.Unlock()
	if id, known := n.byPath[name]; known {
		return id
	}
	id := rand.Uint64() >> 1 // some programs count with a sign
	for id <= rootID || n.byID[id] != "" {
		id = rand.Uint64() >> 1
	}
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
// What is in a folder moves along with it. uncertain surrounds it and writes it down.
func (n *names) renamed(old, name string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for id, inside := range maps.Clone(n.byID) {
		if rest, found := strings.CutPrefix(inside, old+"/"); found {
			n.set(id, name+"/"+rest)
		}
	}
	if id, known := n.byPath[old]; known {
		n.set(id, name)
	} else if id, known := n.byPath[name]; known {
		n.set(id, "")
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

func (n *names) close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.file != nil {
		_ = n.file.Close()
	}
}

func forgetNames(path string) error {
	if err := os.Remove(filepath.Clean(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

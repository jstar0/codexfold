// Only macOS mounts this way. Linux tests it as well.

//go:build !windows

package nfsmount

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jstar0/codexfold/internal/mountfs"
	"github.com/jstar0/codexfold/internal/mountid"
)

const identity = "the identity of this mount"

// client speaks the protocol as macOS does, with one request at a time.
type client struct {
	t          testing.TB
	connection net.Conn
	id         uint32 // of the last request
	repeat     bool   // sends the next one with the same number
}

// lastID counts for the whole system, as in macOS.
var lastID atomic.Uint32

func (c *client) call(program, procedure uint32, arguments func(*encoder)) *decoder {
	c.t.Helper()
	if !c.repeat {
		c.id = lastID.Add(1)
	}
	c.repeat = false
	request := &encoder{data: make([]byte, 4)}
	for _, value := range []uint32{c.id, 0, 2, program, version3, procedure, 1, 0, 0, 0} {
		request.uint32(value)
	}
	if arguments != nil {
		arguments(request)
	}
	binary.BigEndian.PutUint32(request.data, uint32(len(request.data)-4)|1<<31)
	if _, err := c.connection.Write(request.data); err != nil {
		c.t.Fatal(err)
	}
	record, err := readRecord(c.connection)
	if err != nil {
		c.t.Fatal(err)
	}
	reply := &decoder{data: record}
	if id := reply.uint32(); id != c.id {
		c.t.Fatalf("answer to %d, asked %d", id, c.id)
	}
	for _, want := range []uint32{1, 0, 0, 0, acceptSuccess} {
		if got := reply.uint32(); got != want {
			c.t.Fatalf("procedure %d: reply header has %d instead of %d", procedure, got, want)
		}
	}
	return reply
}

type attributes struct {
	kind, mode uint32
	size, id   uint64
	modified   time.Time
}

func (d *decoder) attributes() (a attributes) {
	a.kind, a.mode = d.uint32(), d.uint32()
	d.take(12)
	a.size = d.uint64()
	d.take(8 + 8 + 8)
	a.id = d.uint64()
	d.take(8)
	a.modified = time.Unix(int64(d.uint32()), int64(d.uint32()))
	d.take(8)
	return a
}

func (d *decoder) after() (a attributes, known bool) {
	if known = d.bool(); known {
		a = d.attributes()
	}
	return a, known
}

func (d *decoder) change() (a attributes, known bool) {
	if d.bool() {
		d.take(24)
	}
	return d.after()
}

func (c *client) done(reply *decoder) {
	c.t.Helper()
	if reply.err != nil || len(reply.data) != 0 {
		c.t.Fatalf("the reply does not have the length it says: %v, %d bytes left", reply.err, len(reply.data))
	}
}

func (c *client) root() []byte {
	reply := c.call(programMount, 1, func(e *encoder) { e.opaque([]byte("/")) })
	if status := reply.uint32(); status != 0 {
		c.t.Fatalf("mount: %d", status)
	}
	return reply.opaque(64)
}

func (c *client) lookup(directory []byte, name string) ([]byte, attributes, uint32) {
	c.t.Helper()
	reply := c.call(programNFS, 3, func(e *encoder) { e.opaque(directory); e.opaque([]byte(name)) })
	status := reply.uint32()
	var handle []byte
	var a attributes
	if status == 0 {
		handle = reply.opaque(64)
		a, _ = reply.after()
	}
	reply.after()
	c.done(reply)
	return handle, a, status
}

func (c *client) attributes(handle []byte) (a attributes, status uint32) {
	c.t.Helper()
	reply := c.call(programNFS, 1, func(e *encoder) { e.opaque(handle) })
	if status = reply.uint32(); status == 0 {
		a = reply.attributes()
	}
	c.done(reply)
	return a, status
}

func (c *client) read(handle []byte, offset uint64, count uint32) ([]byte, uint32) {
	c.t.Helper()
	reply := c.call(programNFS, 6, func(e *encoder) { e.opaque(handle); e.uint64(offset); e.uint32(count) })
	status := reply.uint32()
	reply.after()
	if status != 0 {
		c.done(reply)
		return nil, status
	}
	n, end := reply.uint32(), reply.bool()
	data := reply.opaque(maxTransfer)
	c.done(reply)
	if int(n) != len(data) || !end && n < count {
		c.t.Fatalf("read says %d bytes, has %d, and the end is %t", n, len(data), end)
	}
	return data, 0
}

func (c *client) write(handle []byte, offset uint64, data []byte, stable uint32) (uint64, uint32) {
	c.t.Helper()
	reply := c.call(programNFS, 7, func(e *encoder) {
		e.opaque(handle)
		e.uint64(offset)
		e.uint32(uint32(len(data)))
		e.uint32(stable)
		e.opaque(data)
	})
	status := reply.uint32()
	reply.change()
	if status != 0 {
		c.done(reply)
		return 0, status
	}
	if n, kept := reply.uint32(), reply.uint32(); int(n) != len(data) || kept != onDisk {
		c.t.Fatalf("wrote %d of %d, kept %d for %d", n, len(data), kept, stable)
	}
	verifier := reply.uint64()
	c.done(reply)
	return verifier, 0
}

func (c *client) commit(handle []byte) uint32 {
	c.t.Helper()
	reply := c.call(programNFS, 21, func(e *encoder) { e.opaque(handle); e.uint64(0); e.uint32(0) })
	status := reply.uint32()
	reply.change()
	if status == 0 {
		reply.uint64()
	}
	c.done(reply)
	return status
}

func (c *client) added(reply *decoder) ([]byte, uint32) {
	c.t.Helper()
	status := reply.uint32()
	var handle []byte
	if status == 0 {
		if reply.bool() {
			handle = reply.opaque(64)
		}
		reply.after()
	}
	reply.change()
	c.done(reply)
	return handle, status
}

func noAttributes(e *encoder) {
	for range 6 {
		e.uint32(0)
	}
}

func (c *client) create(directory []byte, name string, how uint32, mark uint64) ([]byte, uint32) {
	c.t.Helper()
	return c.added(c.call(programNFS, 8, func(e *encoder) {
		e.opaque(directory)
		e.opaque([]byte(name))
		e.uint32(how)
		if how == createMarked {
			e.uint64(mark)
		} else {
			noAttributes(e)
		}
	}))
}

func (c *client) mkdir(directory []byte, name string) ([]byte, uint32) {
	c.t.Helper()
	return c.added(c.call(programNFS, 9, func(e *encoder) { e.opaque(directory); e.opaque([]byte(name)); noAttributes(e) }))
}

func (c *client) remove(procedure uint32, directory []byte, name string) uint32 {
	c.t.Helper()
	reply := c.call(programNFS, procedure, func(e *encoder) { e.opaque(directory); e.opaque([]byte(name)) })
	status := reply.uint32()
	reply.change()
	c.done(reply)
	return status
}

func (c *client) rename(from []byte, oldName string, to []byte, newName string) uint32 {
	c.t.Helper()
	reply := c.call(programNFS, 14, func(e *encoder) {
		e.opaque(from)
		e.opaque([]byte(oldName))
		e.opaque(to)
		e.opaque([]byte(newName))
	})
	status := reply.uint32()
	reply.change()
	reply.change()
	c.done(reply)
	return status
}

func (c *client) link(handle, directory []byte, name string) uint32 {
	c.t.Helper()
	reply := c.call(programNFS, 15, func(e *encoder) { e.opaque(handle); e.opaque(directory); e.opaque([]byte(name)) })
	status := reply.uint32()
	reply.after()
	reply.change()
	c.done(reply)
	return status
}

func (c *client) truncate(handle []byte, size uint64) uint32 {
	c.t.Helper()
	reply := c.call(programNFS, 2, func(e *encoder) {
		e.opaque(handle)
		for _, value := range []uint32{0, 0, 0, 1} {
			e.uint32(value)
		}
		e.uint64(size)
		for range 3 {
			e.uint32(0)
		}
	})
	status := reply.uint32()
	reply.change()
	c.done(reply)
	return status
}

// list reads a folder in small pieces.
func (c *client) list(directory []byte, plus bool) []string {
	c.t.Helper()
	var names []string
	for cookie := uint64(0); ; {
		procedure := uint32(16)
		if plus {
			procedure = 17
		}
		reply := c.call(programNFS, procedure, func(e *encoder) {
			e.opaque(directory)
			e.uint64(cookie)
			e.uint64(0)
			if plus {
				e.uint32(512)
			}
			e.uint32(1024)
		})
		if len(reply.data) > 1024 {
			c.t.Fatalf("a listing of %d bytes, 1024 were asked for", len(reply.data))
		}
		if status := reply.uint32(); status != 0 {
			c.t.Fatalf("list: %d", status)
		}
		reply.after()
		reply.uint64()
		for reply.bool() {
			reply.uint64()
			names = append(names, string(reply.opaque(maxName)))
			cookie = reply.uint64()
			if plus {
				reply.after()
				if reply.bool() {
					reply.opaque(64)
				}
			}
		}
		end := reply.bool()
		c.done(reply)
		if end {
			slices.Sort(names)
			return names
		}
	}
}

// mounted is a server over an ordinary folder that can be restarted.
type mounted struct {
	*client
	native  string
	options Options
	stop    func()
	// around replaces what is served, if it is not nil.
	around func(Files) Files
}

func start(t testing.TB) *mounted {
	t.Helper()
	// The path of a socket has to be short.
	sockets, err := os.MkdirTemp("", "nfs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockets) })
	m := &mounted{native: t.TempDir(), options: Options{
		SocketPath: filepath.Join(sockets, "s"), NamesPath: filepath.Join(sockets, "names"), Identity: []byte(identity),
		Recorder: func(message string) { t.Error(message) },
	}}
	for _, name := range []string{"sessions", "archived_sessions"} {
		if err := os.Mkdir(filepath.Join(m.native, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	m.run(t)
	t.Cleanup(func() { m.stop() })
	return m
}

func (m *mounted) run(t testing.TB) {
	t.Helper()
	filesystem := mountfs.NewCanonical()
	filesystem.SetNativeRoot(m.native)
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	var files Files = filesystem
	if m.around != nil {
		files = m.around(files)
	}
	go func() { ended <- Serve(ctx, files, m.options) }()
	m.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-ended; err != nil {
			t.Error(err)
		}
	})
	m.client = &client{t: t, connection: dial(t, m.options.SocketPath)}
}

func dial(t testing.TB, path string) net.Conn {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		connection, err := net.Dial("unix", path)
		if err == nil {
			t.Cleanup(func() { _ = connection.Close() })
			return connection
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

func (m *mounted) sessions() []byte {
	m.t.Helper()
	handle, a, status := m.lookup(m.root(), "sessions")
	if status != 0 || a.kind != typeDirectory {
		m.t.Fatalf("sessions: status %d, kind %d", status, a.kind)
	}
	return handle
}

func TestTheIdentityIsServed(t *testing.T) {
	m := start(t)
	root := m.root()
	if names := m.list(root, false); !slices.Equal(names, []string{".", "..", mountid.Path, "archived_sessions", "sessions"}) {
		t.Fatalf("the mounted folder has %q", names)
	}
	handle, a, status := m.lookup(root, mountid.Path)
	if status != 0 || a.size != uint64(len(identity)) {
		t.Fatalf("status %d, size %d", status, a.size)
	}
	if data, status := m.read(handle, 4, 100); status != 0 || string(data) != identity[4:] {
		t.Fatalf("status %d, %q", status, data)
	}
	if _, status := m.write(handle, 0, []byte("x"), 0); status != 30 {
		t.Fatalf("writing the identity: %d", status)
	}
	if status := m.truncate(handle, 0); status != 1 {
		t.Fatalf("emptying the identity: %d", status)
	}
}

func TestAFileStaysTheSameWhenItIsRenamedAndWhenTheServiceRestarts(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	day, status := m.mkdir(sessions, "day")
	if status != 0 {
		t.Fatal(status)
	}
	handle, status := m.create(day, "a", createAny, 0)
	if status != 0 {
		t.Fatal(status)
	}
	verifier, status := m.write(handle, 0, []byte("hello "), 0)
	if status != 0 {
		t.Fatal(status)
	}
	before, _ := m.attributes(handle)
	if status := m.rename(day, "a", sessions, "b"); status != 0 {
		t.Fatal(status)
	}
	// A new file of the old name is another one.
	other, status := m.create(day, "a", createNew, 0)
	if status != 0 || bytes.Equal(other, handle) {
		t.Fatalf("status %d, %x and %x", status, other, handle)
	}
	m.stop()
	m.run(t)
	again, status := m.write(handle, 6, []byte("world"), 0)
	if status != 0 || again != verifier {
		t.Fatalf("status %d; nothing has to be written again: %d and %d", status, verifier, again)
	}
	if status := m.commit(handle); status != 0 {
		t.Fatal(status)
	}
	if data, status := m.read(handle, 0, 100); status != 0 || string(data) != "hello world" {
		t.Fatalf("status %d, %q", status, data)
	}
	after, status := m.attributes(handle)
	if status != 0 || after.id != before.id || after.size != 11 {
		t.Fatalf("status %d, %+v was %+v", status, after, before)
	}
	if data, err := os.ReadFile(filepath.Join(m.native, "sessions", "b")); err != nil || string(data) != "hello world" {
		t.Fatalf("%q, %v", data, err)
	}
	if status := m.remove(12, sessions, "b"); status != 0 {
		t.Fatal(status)
	}
	if _, status := m.attributes(handle); status != 70 {
		t.Fatalf("a deleted file: %d", status)
	}
	if fresh, status := m.create(sessions, "b", createAny, 0); status != 0 || bytes.Equal(fresh, handle) {
		t.Fatalf("status %d; a new file must not pass for the deleted one", status)
	}
}

// A program that has a file open must never reach another one through its number,
// also when the table could not be written or the service ended in the middle.
func TestANumberNeverLeadsToAnotherFile(t *testing.T) {
	old := rewriteWait
	rewriteWait = 0
	defer func() { rewriteWait = old }()
	folder := t.TempDir()
	path := filepath.Join(folder, "names")
	open := func() *names {
		t.Helper()
		n, err := openNames(path, func(message string) { t.Error(message) })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(n.close)
		return n
	}
	// where says what the handle leads to after the service has restarted.
	where := func(handle []byte) string {
		t.Helper()
		_, name, _ := open().find(handle)
		return name
	}
	n := open()
	n.id("/other")
	a, b := n.handle(n.id("/a")), n.handle(n.id("/b"))
	if got := where(a) + where(b); got != "/a/b" {
		t.Fatal(got)
	}
	settled := n.uncertain("/a", "/b")
	if got := where(a) + where(b); got != "" {
		t.Errorf("in the middle of a rename: %s", got)
	}
	n.renamed("/a", "/b")
	settled()
	if got := where(a); got != "/b" || where(b) != "" {
		t.Errorf("renamed: %q and %q", got, where(b))
	}
	settled = n.uncertain("/b", "/c") // and it fails
	settled()
	if got := where(a); got != "/b" {
		t.Errorf("not renamed: %q", got)
	}
	// The last line is cut off.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(data, "77 \"/b"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := where(a); got != "/b" {
		t.Errorf("a line that is cut off: %q", got)
	}

	// The disk is full: nothing more can be written.
	n = open()
	createTable = func(path string) (*os.File, error) {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			return nil, err
		}
		return os.Open(path)
	}
	defer func() { createTable = newTable }()
	_ = n.file.Close()
	c := n.handle(n.id("/c"))
	settled = n.uncertain("/b", "/c")
	n.renamed("/b", "/c")
	settled()
	if _, name, _ := n.find(a); name != "/c" {
		t.Errorf("without a table: %q", name)
	}
	if got := where(a) + where(c); got != "" {
		t.Errorf("after a change that was not written down: %s", got)
	}
	// There is room again.
	createTable = newTable
	n.id("/d")
	if got := where(a); got != "/c" {
		t.Errorf("with room again: %q", got)
	}
}

func TestANewFileIsCreatedOnce(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	first, status := m.create(sessions, "a", createMarked, 7)
	if status != 0 {
		t.Fatal(status)
	}
	if again, status := m.create(sessions, "a", createMarked, 7); status != 0 || !bytes.Equal(first, again) {
		t.Fatalf("the same request again: %d", status)
	}
	if _, status := m.create(sessions, "a", createMarked, 8); status != 17 {
		t.Fatalf("somebody else: %d", status)
	}
	if _, status := m.create(sessions, "a", createNew, 0); status != 17 {
		t.Fatalf("a new file that exists: %d", status)
	}
	if _, status := m.create(sessions, "a", createAny, 0); status != 0 {
		t.Fatalf("any file: %d", status)
	}
}

// Codex puts a finished file in its place this way: a second name, which must not
// be taken, and then the first one goes.
func TestAFileIsPutInAPlaceThatHasToBeFree(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	file, _ := m.create(sessions, "new", createNew, 0)
	m.write(file, 0, []byte("content"), 0)
	if status := m.link(file, sessions, "place"); status != 0 {
		t.Fatalf("link: %d", status)
	}
	if status := m.link(file, sessions, "place"); status != 0 {
		t.Errorf("the same once more: %d", status)
	}
	other, _ := m.create(sessions, "other", createNew, 0)
	if status := m.link(other, sessions, "place"); status != 13 {
		t.Errorf("link to a name that is taken: %d", status)
	}
	if status := m.remove(12, sessions, "other"); status != 0 {
		t.Fatalf("remove: %d", status)
	}
	if status := m.remove(12, sessions, "new"); status != 0 {
		t.Fatalf("remove: %d", status)
	}
	place, a, status := m.lookup(sessions, "place")
	if data, _ := m.read(place, 0, 100); status != 0 || a.size != 7 || string(data) != "content" {
		t.Errorf("status %d, %d bytes, %q", status, a.size, data)
	}
	if names := m.list(sessions, true); !slices.Equal(names, []string{".", "..", "place"}) {
		t.Errorf("the folder lists %v", names)
	}
}

// Two programs ask for the same at the same moment, and macOS tells both that it
// worked if the second one is told the plain truth.
func TestTheSecondOfTwoProgramsDoesNotHearThatItWorked(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	if _, status := m.mkdir(sessions, "lock"); status != 0 {
		t.Fatal(status)
	}
	for _, when := range []string{"at once", "right after a restart"} {
		if _, status := m.mkdir(sessions, "lock"); status != 13 {
			t.Errorf("%s: a folder that another program made: %d", when, status)
		}
		if status := m.rename(sessions, "gone", sessions, "mine"); status != 13 {
			t.Errorf("%s: a file that another program took: %d", when, status)
		}
		m.stop()
		m.run(t)
	}
}

// macOS sends a request again if the service ended before it got the reply. It gets
// the same reply, and nothing is done twice.
func TestARequestThatComesAgainIsNotDoneTwice(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	restart := func() {
		id := m.id
		m.stop()
		m.run(t)
		m.id, m.repeat = id, true
	}
	folder, status := m.mkdir(sessions, "lock")
	if status != 0 {
		t.Fatal(status)
	}
	restart()
	if again, status := m.mkdir(sessions, "lock"); status != 0 || !bytes.Equal(folder, again) {
		t.Errorf("a folder: %d", status)
	}
	if _, status := m.mkdir(sessions, "lock"); status != 13 {
		t.Fatal(status)
	}
	restart()
	if _, status := m.mkdir(sessions, "lock"); status != 13 {
		t.Errorf("a folder of another program: %d", status)
	}
	file, status := m.create(sessions, "new", createMarked, 7)
	if status != 0 {
		t.Fatal(status)
	}
	restart()
	if again, status := m.create(sessions, "new", createMarked, 7); status != 0 || !bytes.Equal(file, again) {
		t.Errorf("a file: %d", status)
	}
	m.write(file, 0, []byte("first"), 0)
	if status := m.rename(sessions, "new", sessions, "place"); status != 0 {
		t.Fatal(status)
	}
	// Another program makes a file of the old name before the request comes again.
	if err := os.WriteFile(filepath.Join(m.native, "sessions", "new"), []byte("second"), 0o600); err != nil {
		t.Fatal(err)
	}
	restart()
	if status := m.rename(sessions, "new", sessions, "place"); status != 0 {
		t.Errorf("a rename: %d", status)
	}
	if data, err := os.ReadFile(filepath.Join(m.native, "sessions", "place")); string(data) != "first" {
		t.Errorf("the rename was done twice: %q, %v", data, err)
	}

	// The service ended in the middle: nobody knows whether it was done.
	if _, status := m.mkdir(sessions, "half"); status != 0 {
		t.Fatal(status)
	}
	id := m.id
	m.stop()
	n, err := openNames(m.options.NamesPath, m.options.record)
	if err != nil {
		t.Fatal(err)
	}
	last := n.order[len(n.order)-1]
	last.reply, last.done = nil, nil
	if err := n.rewrite(); err != nil {
		t.Fatal(err)
	}
	n.close()
	m.run(t)
	m.id, m.repeat = id, true
	if _, status := m.mkdir(sessions, "half"); status != 17 {
		t.Errorf("macOS has to take it for its own: %d", status)
	}
}

// The number of a request comes again with another one, as it can after the
// computer was restarted.
func TestTheSameNumberForAnotherRequest(t *testing.T) {
	m := start(t)
	first, _ := m.create(m.sessions(), "first", createNew, 0)
	m.write(first, 0, []byte("first"), 2)
	for range 2 {
		id := m.id - 1 // the creation
		m.stop()
		m.run(t)
		sessions := m.sessions()
		m.id, m.repeat = id, true
		second, status := m.create(sessions, "second", createAny, 0)
		if status != 0 {
			t.Fatal(status)
		}
		m.write(second, 0, []byte("SECOND"), 2)
	}
	if data, _ := m.read(first, 0, 100); string(data) != "first" {
		t.Errorf("the first file has %q now", data)
	}
}

func TestARequestInWorkIsNotForgotten(t *testing.T) {
	n, err := openNames(filepath.Join(t.TempDir(), "names"), func(message string) { t.Error(message) })
	if err != nil {
		t.Fatal(err)
	}
	defer n.close()
	first, _, _ := n.begin(1, 1)
	for id := range uint32(2 * maxAnswers) {
		other, _, _ := n.begin(1000+id, 1)
		n.end(other, []byte("other"))
	}
	if len(n.order) != maxAnswers || len(n.answers) != maxAnswers {
		t.Errorf("%d and %d requests are kept", len(n.order), len(n.answers))
	}
	repeated, replaced := make(chan string), make(chan string)
	ask := func(to chan string, request uint64) {
		entry, reply, _ := n.begin(1, request)
		if reply == nil {
			n.end(entry, []byte("done again"))
		}
		to <- string(reply)
	}
	go ask(repeated, 1)
	select {
	case reply := <-repeated:
		t.Fatalf("it was not waited for: %q", reply)
	case <-time.After(100 * time.Millisecond):
	}
	// Another request of the same number does not wait, and leaves the first one alone.
	go ask(replaced, 2)
	if reply := <-replaced; reply != "" {
		t.Errorf("another request got %q", reply)
	}
	n.end(first, []byte("reply"))
	if reply := <-repeated; reply != "reply" {
		t.Errorf("the repeated request got %q", reply)
	}
}

func TestTheTableStaysShort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "names")
	n, err := openNames(path, func(message string) { t.Error(message) })
	if err != nil {
		t.Fatal(err)
	}
	a := n.handle(n.id("/a0"))
	for i := range 4000 {
		settled := n.uncertain(fmt.Sprintf("/a%d", i))
		n.renamed(fmt.Sprintf("/a%d", i), fmt.Sprintf("/a%d", i+1))
		settled()
		request, _, _ := n.begin(uint32(i), 1)
		n.end(request, []byte("0123456789"))
	}
	n.close()
	data, err := os.ReadFile(path)
	if lines := bytes.Count(data, []byte("\n")); err != nil || lines > 3000 {
		t.Errorf("%d lines, %v", lines, err)
	}
	if n, err = openNames(path, func(message string) { t.Error(message) }); err != nil {
		t.Fatal(err)
	}
	defer n.close()
	if _, name, _ := n.find(a); name != "/a4000" {
		t.Errorf("the file is at %q", name)
	}
	if _, reply, _ := n.begin(3999, 1); string(reply) != "0123456789" {
		t.Errorf("the reply is %q", reply)
	}
	if _, reply, again := n.begin(1, 1); reply != nil || again {
		t.Errorf("an old request: %q, %t", reply, again)
	}
}

// A reader that opened the old file while a writer put another one in its place must
// not stay.
func TestAReaderDoesNotKeepTheFileBeforeAWriter(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	file, _ := m.create(sessions, "a", createNew, 0)
	m.write(file, 0, []byte("old"), 0)
	m.stop()
	slow := &slowReader{opened: make(chan struct{}), goOn: make(chan struct{})}
	m.around = func(files Files) Files { slow.Files = files; return slow }
	m.run(t)
	sessions = m.sessions()
	place := filepath.Join(m.native, "sessions", "a")
	slow.replace = func() {
		if err := errors.Join(os.WriteFile(place+".new", []byte("old"), 0o600), os.Rename(place+".new", place)); err != nil {
			t.Error(err)
		}
	}
	slow.armed.Store(true)
	reader := &client{t: t, connection: dial(t, m.options.SocketPath)}
	read := make(chan struct{})
	go func() {
		defer close(read)
		reader.read(file, 0, 10)
	}()
	<-slow.opened
	if _, status := m.write(file, 0, []byte("new"), 2); status != 0 {
		t.Fatal(status)
	}
	close(slow.goOn)
	<-read
	if data, status := m.read(file, 0, 10); status != 0 || string(data) != "new" {
		t.Errorf("after a confirmed write: %d, %q", status, data)
	}
}

// slowReader lets a writer replace the file after a reader opened it, and before the
// reader goes on.
type slowReader struct {
	Files
	armed        atomic.Bool
	opened, goOn chan struct{}
	replace      func()
}

func (s *slowReader) Open(name string, flags int) (uint64, syscall.Errno) {
	if flags&(os.O_WRONLY|os.O_RDWR) != 0 {
		if s.replace != nil {
			s.replace()
		}
		return s.Files.Open(name, flags)
	}
	handle, errno := s.Files.Open(name, flags)
	if s.armed.Swap(false) {
		close(s.opened)
		<-s.goOn
	}
	return handle, errno
}

// Renaming between two names of one file does nothing, and both stay.
func TestTwoNamesOfOneFileStay(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	file, _ := m.create(sessions, "a", createNew, 0)
	m.write(file, 0, []byte("content"), 0)
	if err := os.Link(filepath.Join(m.native, "sessions", "a"), filepath.Join(m.native, "sessions", "b")); err != nil {
		t.Fatal(err)
	}
	other, _, status := m.lookup(sessions, "b")
	if status != 0 {
		t.Fatal(status)
	}
	if status := m.rename(sessions, "a", sessions, "b"); status != 0 {
		t.Fatal(status)
	}
	for name, handle := range map[string][]byte{"a": file, "b": other} {
		if data, status := m.read(handle, 0, 100); status != 0 || string(data) != "content" {
			t.Errorf("%s: %d, %q", name, status, data)
		}
	}
}

// busy refuses to delete for a while, or to open for writing.
type busy struct {
	Files
	until time.Time
}

func (b busy) Unlink(name string) syscall.Errno {
	if time.Now().Before(b.until) {
		return syscall.EBUSY
	}
	return b.Files.Unlink(name)
}

func (b busy) Open(name string, flags int) (uint64, syscall.Errno) {
	if flags&os.O_CREATE == 0 && flags&(os.O_WRONLY|os.O_RDWR) != 0 && time.Now().Before(b.until) {
		return 0, syscall.EAGAIN
	}
	return b.Files.Open(name, flags)
}

// A file that something else has is waited for. If that takes too long, the program
// hears it. The answer "later" of the protocol would make it wait without an end.
func TestABusyFileIsWaitedForButNotForever(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	for _, name := range []string{"one", "two"} {
		m.create(sessions, name, createNew, 0)
	}
	before := busyPatience
	defer func() { busyPatience = before }()
	again := func(busyFor, patience time.Duration) (file, sessions []byte) {
		m.stop()
		busyPatience = patience
		m.around = func(files Files) Files { return busy{files, time.Now().Add(busyFor)} }
		m.run(t)
		sessions = m.sessions()
		file, _, _ = m.lookup(sessions, "two")
		return file, sessions
	}
	file, sessions := again(300*time.Millisecond, time.Minute)
	if _, status := m.write(file, 0, []byte("content"), 2); status != 0 {
		t.Errorf("write to a file that is busy for a moment: %d", status)
	}
	file, sessions = again(300*time.Millisecond, time.Minute)
	if status := m.remove(12, sessions, "one"); status != 0 {
		t.Errorf("delete a file that is busy for a moment: %d", status)
	}
	file, sessions = again(time.Hour, 200*time.Millisecond)
	if _, status := m.write(file, 0, []byte("other"), 2); status != 16 {
		t.Errorf("write to a file that stays busy: %d", status)
	}
	if status := m.remove(12, sessions, "two"); status != 16 {
		t.Errorf("delete a file that stays busy: %d", status)
	}
	if data, _ := m.read(file, 0, 100); string(data) != "content" {
		t.Errorf("the file has %q", data)
	}
	m.stop()
}

func TestAListingGoesOnWhileFilesComeAndGo(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	var all []string
	for n := range 200 {
		name := fmt.Sprintf("session-%03d.jsonl", n)
		all = append(all, name)
		if err := os.WriteFile(filepath.Join(m.native, "sessions", name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, plus := range []bool{false, true} {
		if names := m.list(sessions, plus); !slices.Equal(names, append([]string{".", ".."}, all...)) {
			t.Fatalf("plus=%t: %d names of %d", plus, len(names), len(all)+2)
		}
	}
	// Delete each file as soon as it is listed, as rm -r does.
	for cookie, seen := uint64(0), 0; ; {
		reply := m.call(programNFS, 16, func(e *encoder) { e.opaque(sessions); e.uint64(cookie); e.uint64(0); e.uint32(1024) })
		reply.uint32()
		reply.after()
		reply.uint64()
		for reply.bool() {
			reply.uint64()
			name := string(reply.opaque(maxName))
			cookie = reply.uint64()
			if strings.HasPrefix(name, "session-") {
				seen++
				if status := m.remove(12, sessions, name); status != 0 {
					t.Fatal(status)
				}
			}
		}
		if reply.bool() {
			if seen != len(all) {
				t.Fatalf("%d of %d files listed", seen, len(all))
			}
			return
		}
	}
}

func TestWhatIsWrongIsRefused(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	if _, _, status := m.lookup(sessions, "missing"); status != 2 {
		t.Errorf("missing file: %d", status)
	}
	if _, _, status := m.lookup(sessions, strings.Repeat("x", 256)); status != 63 {
		t.Errorf("long name: %d", status)
	}
	if _, _, status := m.lookup(sessions, "a/../../b"); status != 22 {
		t.Errorf("a path for a name: %d", status)
	}
	if _, a, status := m.lookup(m.root(), ".."); status != 0 || a.id != rootID {
		t.Errorf("above the mounted folder: status %d, file %d", status, a.id)
	}
	if _, status := m.create(m.root(), "a", createAny, 0); status == 0 {
		t.Error("a file next to the session folders was created")
	}
	for _, handle := range [][]byte{nil, make([]byte, 16), append(slices.Clone(sessions), 0)} {
		if _, status := m.attributes(handle); status != 70 {
			t.Errorf("handle %x: %d", handle, status)
		}
	}
	if status := m.link(sessions, sessions, "a"); status != 1 {
		t.Errorf("a second name for a folder: %d", status)
	}
	// Nonsense ends the connection or is answered, and the next one works.
	for range 200 {
		junk := make([]byte, rand.IntN(200))
		for n := range junk {
			junk[n] = byte(rand.Uint32())
		}
		connection := dial(t, m.options.SocketPath)
		for _, value := range []uint32{uint32(len(junk)+40) | 1<<31, 1, 0, 2, programNFS, version3, rand.Uint32N(22), 1, 0, 0, 0} {
			_ = binary.Write(connection, binary.BigEndian, value)
		}
		_, _ = connection.Write(junk)
		if _, err := readRecord(connection); err != nil {
			t.Fatalf("no answer to nonsense: %v", err)
		}
		_ = connection.Close()
	}
	connection := dial(t, m.options.SocketPath)
	_, _ = connection.Write([]byte{0xff, 0xff, 0xff, 0xff})
	if _, err := io.ReadAll(connection); err != nil {
		t.Fatal(err)
	}
	m.sessions()
}

// TestItDoesWhatAnOrdinaryFolderDoes makes random changes here and in memory,
// with a restart now and then, and compares.
func TestItDoesWhatAnOrdinaryFolderDoes(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	type model struct {
		handle []byte
		data   []byte
	}
	files := map[string]*model{}
	random := rand.New(rand.NewPCG(1, 2))
	name := func() string { return fmt.Sprintf("f%d", random.IntN(6)) }
	for step := range 4000 {
		n := name()
		f := files[n]
		switch action := random.IntN(20); {
		case f == nil:
			handle, status := m.create(sessions, n, createNew, 0)
			if status != 0 {
				t.Fatalf("step %d: create %d", step, status)
			}
			files[n] = &model{handle: handle}
		case action < 10:
			offset := random.IntN(len(f.data) + 1)
			if action < 6 {
				offset = len(f.data)
			} else if action == 9 {
				offset = len(f.data) + random.IntN(5000)
			}
			data := bytes.Repeat([]byte{byte(random.Uint32())}, 1+random.IntN(3000))
			if _, status := m.write(f.handle, uint64(offset), data, uint32(random.IntN(50)/49)*2); status != 0 {
				t.Fatalf("step %d: write %d", step, status)
			}
			if missing := offset + len(data) - len(f.data); missing > 0 {
				f.data = append(f.data, make([]byte, missing)...)
			}
			copy(f.data[offset:], data)
		case action < 12:
			size := random.IntN(len(f.data) + 2000)
			if status := m.truncate(f.handle, uint64(size)); status != 0 {
				t.Fatalf("step %d: truncate %d", step, status)
			}
			f.data = append(f.data, make([]byte, max(0, size-len(f.data)))...)[:size]
		case action < 14:
			target := name()
			if status := m.rename(sessions, n, sessions, target); status != 0 {
				t.Fatalf("step %d: rename %d", step, status)
			}
			delete(files, n)
			files[target] = f
		case action < 15:
			if status := m.remove(12, sessions, n); status != 0 {
				t.Fatalf("step %d: remove %d", step, status)
			}
			if _, status := m.read(f.handle, 0, 1); status != 70 {
				t.Fatalf("step %d: read a deleted file: %d", step, status)
			}
			delete(files, n)
		case action == 15 && step%10 == 0:
			m.stop()
			m.run(t)
		}
		if f := files[n]; f != nil {
			a, status := m.attributes(f.handle)
			data, readStatus := m.read(f.handle, 0, maxTransfer)
			if status != 0 || readStatus != 0 || a.size != uint64(len(f.data)) || !bytes.Equal(data, f.data) {
				t.Fatalf("step %d, %s: status %d and %d, %d bytes of %d", step, n, status, readStatus, len(data), len(f.data))
			}
		}
	}
	m.stop()
	for n, f := range files {
		if data, err := os.ReadFile(filepath.Join(m.native, "sessions", n)); err != nil || !bytes.Equal(data, f.data) {
			t.Errorf("%s: %d bytes of %d, %v", n, len(data), len(f.data), err)
		}
	}
}

func TestManyAtOnce(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	var all sync.WaitGroup
	for worker := range 8 {
		c := &client{t: t, connection: dial(t, m.options.SocketPath)}
		all.Go(func() {
			own := fmt.Sprintf("own-%d", worker)
			var want []byte
			handle, status := c.create(sessions, own, createAny, 0)
			if status != 0 {
				t.Errorf("create: %d", status)
				return
			}
			for n := range 200 {
				line := fmt.Appendf(nil, "%d %d\n", worker, n)
				if _, status := c.write(handle, uint64(len(want)), line, 0); status != 0 {
					t.Errorf("write: %d", status)
				}
				want = append(want, line...)
				if n%20 == 0 {
					next := fmt.Sprintf("own-%d-%d", worker, n)
					if status := c.rename(sessions, own, sessions, next); status != 0 {
						t.Errorf("rename: %d", status)
					}
					own = next
					c.list(sessions, n%40 == 0)
				}
			}
			if data, status := c.read(handle, 0, maxTransfer); status != 0 || !bytes.Equal(data, want) {
				t.Errorf("status %d, %d bytes of %d", status, len(data), len(want))
			}
		})
	}
	all.Wait()
}

func TestAFileIsFoundWhileItIsRenamed(t *testing.T) {
	m := start(t)
	sessions := m.sessions()
	handle, status := m.create(sessions, "a", createAny, 0)
	if status != 0 {
		t.Fatal(status)
	}
	done := make(chan struct{})
	renamer := &client{t: t, connection: dial(t, m.options.SocketPath)}
	go func() {
		defer close(done)
		for n := range 400 {
			names := []string{"a", "b"}
			if status := renamer.rename(sessions, names[n%2], sessions, names[1-n%2]); status != 0 {
				t.Errorf("rename: %d", status)
			}
		}
	}()
	for n := uint64(0); ; n++ {
		if _, status := m.write(handle, n, []byte{byte(n)}, 0); status != 0 {
			t.Fatalf("write %d: %d", n, status)
		}
		if data, status := m.read(handle, n, 1); status != 0 || !bytes.Equal(data, []byte{byte(n)}) {
			t.Fatalf("read %d: %d, %v", n, status, data)
		}
		select {
		case <-done:
			return
		default:
		}
	}
}

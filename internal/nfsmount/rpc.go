// Package nfsmount answers the NFS client that macOS brings along, so that the
// session folders can be mounted without the file system extension.
//
// This is the spare way, for a Mac on which the extension cannot be started. The
// client talks to a socket in a folder that only its owner may enter. Nothing
// listens on the network. The protocol is NFS version 3 (RFC 1813) with its mount
// protocol, over ONC RPC (RFC 5531).
package nfsmount

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"
	"time"
)

const (
	programNFS   = 100003
	programMount = 100005
	version3     = 3

	// maxTransfer is the most that one read or write carries.
	maxTransfer = 1 << 20
	maxRecord   = maxTransfer + 1<<16
	// maxRequests bounds the requests of one mount that are worked on at once.
	maxRequests = 32
)

// busyPatience is how long a request waits for a file that something else has,
// before the program is told.
var busyPatience = 5 * time.Second

// Answers to a call as a whole (RFC 5531).
const (
	acceptSuccess         = 0
	acceptProgUnavailable = 1
	acceptProgMismatch    = 2
	acceptProcUnavailable = 3
	acceptGarbage         = 4
	acceptSystemError     = 5
)

// Serve answers on the socket at options.SocketPath until ctx ends.
func Serve(ctx context.Context, files Files, options Options) error {
	if !filepath.IsAbs(options.SocketPath) || !filepath.IsAbs(options.NamesPath) {
		return errors.New("the spare mount needs absolute paths")
	}
	if err := os.Remove(options.SocketPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove the old socket of the spare mount: %w", err)
	}
	names, err := openNames(options.NamesPath, options.record)
	if err != nil {
		return err
	}
	defer names.close()
	s, err := newServer(files, names, options)
	if err != nil {
		return err
	}
	defer s.opened.closeAll()
	listener, err := net.Listen("unix", options.SocketPath)
	if err != nil {
		return fmt.Errorf("listen for the spare mount: %w", err)
	}
	if err := os.Chmod(options.SocketPath, 0o600); err != nil {
		_ = listener.Close()
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	var connections sync.WaitGroup
	defer connections.Wait()
	defer cancel()
	context.AfterFunc(ctx, func() { _ = listener.Close() })
	go s.opened.closeIdle(ctx)
	for {
		connection, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("accept for the spare mount: %w", err)
		}
		connections.Go(func() {
			stop := context.AfterFunc(ctx, func() { _ = connection.Close() })
			defer stop()
			defer connection.Close()
			s.serve(connection)
		})
	}
}

// serve answers one connection. Requests are worked on at the same time, and each
// is answered when it is done.
func (s *server) serve(connection net.Conn) {
	var writing sync.Mutex
	var requests sync.WaitGroup
	defer requests.Wait()
	free := make(chan struct{}, maxRequests)
	for {
		record, err := readRecord(connection)
		if err != nil {
			return
		}
		free <- struct{}{}
		requests.Go(func() {
			defer func() { <-free }()
			reply := s.answer(record)
			if reply == nil {
				return
			}
			binary.BigEndian.PutUint32(reply, uint32(len(reply)-4)|1<<31)
			writing.Lock()
			defer writing.Unlock()
			if _, err := connection.Write(reply); err != nil {
				_ = connection.Close() // macOS connects again and asks again.
			}
		})
	}
}

// readRecord reads one request, which may come in several pieces.
func readRecord(connection io.Reader) ([]byte, error) {
	var record []byte
	for {
		var header [4]byte
		if _, err := io.ReadFull(connection, header[:]); err != nil {
			return nil, err
		}
		size := binary.BigEndian.Uint32(header[:])
		last := size>>31 != 0
		size &= 1<<31 - 1
		if int(size) > maxRecord-len(record) {
			return nil, errors.New("the request is too long")
		}
		begin := len(record)
		record = append(record, make([]byte, size)...)
		if _, err := io.ReadFull(connection, record[begin:]); err != nil {
			return nil, err
		}
		if last {
			return record, nil
		}
	}
}

// answer returns the reply to one call, with room for its length in front.
func (s *server) answer(record []byte) (reply []byte) {
	request := &decoder{data: record}
	id, kind, rpc := request.uint32(), request.uint32(), request.uint32()
	program, version, procedure := request.uint32(), request.uint32(), request.uint32()
	for range 2 { // who asks, and how that is proved; the folder of the socket decides
		request.uint32()
		request.opaque(400)
	}
	if request.err != nil || kind != 0 || rpc != 2 {
		return nil
	}
	header := func(status uint32) *encoder {
		out := &encoder{data: make([]byte, 4, 256)}
		for _, value := range []uint32{id, 1, 0, 0, 0, status} {
			out.uint32(value)
		}
		return out
	}
	procedures := s.procedures[program]
	switch {
	case procedures == nil:
		return header(acceptProgUnavailable).data
	case version != version3:
		out := header(acceptProgMismatch)
		out.uint32(version3)
		out.uint32(version3)
		return out.data
	case procedures[procedure] == nil && procedure != 0:
		return header(acceptProcUnavailable).data
	}
	if procedure == 0 { // are you there?
		return header(acceptSuccess).data
	}
	if program == programNFS && changesFolder[procedure] {
		sum := sha256.Sum256(append([]byte{byte(procedure)}, request.data...))
		var entry *answer
		if entry, reply, request.again = s.names.begin(id, binary.BigEndian.Uint64(sum[:])); reply != nil {
			return reply
		}
		defer func() { s.names.end(entry, reply) }()
	}
	defer func() {
		if fault := recover(); fault != nil {
			s.options.record(fmt.Sprintf("spare mount: program %d procedure %d: %v\n%s", program, procedure, fault, debug.Stack()))
			reply = header(acceptSystemError).data
		}
	}()
	for deadline := time.Now().Add(busyPatience); ; time.Sleep(20 * time.Millisecond) {
		// Nothing has happened yet when the file is busy, and no lock is held here.
		call, out := *request, header(acceptSuccess)
		procedures[procedure](&call, out)
		if call.err != nil {
			return header(acceptGarbage).data
		}
		if !out.busy || time.Now().After(deadline) {
			return out.data
		}
	}
}

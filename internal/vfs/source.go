package vfs

import (
	"errors"
	"io"
	"os"
	"sync"
)

// source is where the folded part of a file is read from. What it keeps open,
// one generation of packs, is let go once nobody reads from it any more.
type source struct {
	view *View

	mu      sync.Mutex
	closers []io.Closer
	readers int
	closed  bool
}

func (s *source) hold() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return os.ErrClosed
	}
	s.readers++
	return nil
}

func (s *source) release() error {
	s.mu.Lock()
	s.readers--
	return s.letGoAndUnlock()
}

// close lets nobody new in.
func (s *source) close() error {
	s.mu.Lock()
	s.closed = true
	return s.letGoAndUnlock()
}

func (s *source) letGoAndUnlock() error {
	var closers []io.Closer
	if s.closed && s.readers == 0 {
		closers, s.closers = s.closers, nil
	}
	s.mu.Unlock()
	var result error
	for _, closer := range closers {
		result = errors.Join(result, closer.Close())
	}
	return result
}

// Own makes the session responsible for closing what its reader reads from.
func (s *Session) Own(closer io.Closer) {
	if closer == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.source.mu.Lock()
	defer s.source.mu.Unlock()
	s.source.closers = append(s.source.closers, closer)
}

// Close closes what the session owns. Files that are still open stay readable
// until they are closed.
func (s *Session) Close() error {
	s.mu.Lock()
	source := s.source
	s.mu.Unlock()
	return source.close()
}

// Adopt gives s what loaded knows: the same file, read from disk once more
// because there is a new pack or because another program changed how the file is
// stored. Whoever has the file open goes on using s, so all of them see the same
// content. A second Session beside s would not know what is written through s,
// and would show the file as it was before.
//
// loaded gets what s read from so far, and closing it lets that go. Adopt
// reports false and changes nothing when loaded is not a later look at the file
// that s serves.
func (s *Session) Adopt(loaded *Session) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	loaded.mu.Lock()
	defer loaded.mu.Unlock()
	newer := loaded.state.Generation > s.state.Generation
	if loaded.statePath != s.statePath || !newer && loaded.state.ManifestSHA256 != s.state.ManifestSHA256 {
		return false, nil
	}
	// A concurrent writer can let the reload read this file without
	// checking its last write. That cannot lift a pending restriction.
	if s.recoveryDeferred != nil && (loaded.recoverySkippedForWriter || loaded.state.Generation < s.state.Generation) {
		return false, s.recoveryDeferred
	}
	if newer {
		if s.writerOpen {
			return false, errors.New("the stored file changed while a program has it open for writing")
		}
		s.state = loaded.state
	}
	s.source, loaded.source = loaded.source, s.source
	// An on-demand reader has not attempted recovery. Only the result of
	// an actual recovery can change whether this file is writable.
	if loaded.recoveryDeferred != ErrSessionRecoveryDeferred {
		s.recoveryDeferred = loaded.recoveryDeferred
	}
	return true, nil
}

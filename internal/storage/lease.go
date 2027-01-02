package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Lease struct {
	file      *os.File
	path      string
	shared    bool
	closeOnce sync.Once
	closeErr  error
}

// AcquireReadLease says that the content beside directory is being read. All
// readers lock the same file, and it stays when they are done: only the first
// one needs room for it, so folded files also open on a full disk.
func AcquireReadLease(directory string) (*Lease, error) {
	path := filepath.Join(directory, readLeaseName)
	for attempt := 0; attempt < 1000; attempt++ {
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if errors.Is(err, os.ErrNotExist) {
			if err = PrepareReadLease(directory); errors.Is(err, syscall.ENOSPC) {
				// Another reader may have released the reserve after our failed
				// attempt, so try again even when there was nothing to release.
				_ = releaseReadReserveFor(directory)
				err = PrepareReadLease(directory)
			}
			if err != nil && !leaseBeingRemoved(err) {
				return nil, err
			}
			if err != nil {
				time.Sleep(time.Millisecond)
			}
			continue
		}
		if leaseBeingRemoved(err) {
			time.Sleep(time.Millisecond)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("open read lease: %w", err)
		}
		locked, err := tryShareLease(file)
		if err == nil && locked {
			// The file may have been removed with its content before the lock.
			opened, openedErr := file.Stat()
			current, currentErr := os.Lstat(path)
			if openedErr == nil && currentErr == nil && opened.Mode().IsRegular() && os.SameFile(opened, current) {
				return &Lease{file: file, path: path, shared: true}, nil
			}
		}
		_ = file.Close()
		if err != nil {
			return nil, err
		}
		// Someone is checking for readers right now.
		time.Sleep(time.Millisecond)
	}
	return nil, fmt.Errorf("read lease stays locked: %s", path)
}

// PrepareReadLease puts the file of AcquireReadLease in place while there is
// room for it.
func PrepareReadLease(directory string) error {
	path := filepath.Join(directory, readLeaseName)
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	if err := makeLeaseDirectory(directory); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create read lease: %w", err)
	}
	return file.Close()
}

// ReadLeasePrepared reports whether reading beside directory needs no more room.
func ReadLeasePrepared(directory string) bool {
	info, err := os.Lstat(filepath.Join(directory, readLeaseName))
	return err == nil && info.Mode().IsRegular()
}

func makeLeaseDirectory(directory string) error {
	if err := os.Mkdir(directory, 0o700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("create lease directory: %w", err)
		}
		info, statErr := os.Lstat(directory)
		if statErr != nil {
			return fmt.Errorf("inspect lease directory: %w", statErr)
		}
		if !info.IsDir() {
			return errors.New("lease path is not a directory")
		}
	}
	return nil
}

func AcquireLease(directory string, label string) (*Lease, error) {
	if directory == "" || label == "" || filepath.Base(label) != label || strings.ContainsAny(label, "/\\\x00") {
		return nil, errors.New("lease directory and safe label are required")
	}
	if err := makeLeaseDirectory(directory); err != nil {
		return nil, err
	}
	random := make([]byte, 8)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	path := filepath.Join(directory, fmt.Sprintf(".lease-%s-%d-%s", label, os.Getpid(), hex.EncodeToString(random)))
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create lease file: %w", err)
	}
	locked, err := tryLockLease(file)
	if err != nil || !locked {
		_ = file.Close()
		_ = os.Remove(path)
		if err == nil {
			err = errors.New("new lease file could not be locked")
		}
		return nil, err
	}
	if _, err := fmt.Fprintf(file, "%d\n", os.Getpid()); err != nil {
		_ = unlockLease(file)
		_ = file.Close()
		_ = os.Remove(path)
		return nil, err
	}
	// The lock is the lease, and it ends with this process. The file needs no
	// flush, for a record that means nothing after a crash.
	return &Lease{file: file, path: path}, nil
}

// LeaseFilePrefix is the name prefix every lease file written by AcquireLease
// uses.
const LeaseFilePrefix = ".lease-"

const readLeaseName = LeaseFilePrefix + "readers"

// RecognizedLeaseContent reports whether content is the payload AcquireLease
// writes: one decimal process-ID line, or nothing when a power cut kept the file
// but lost the line. A lease leaked by a killed process keeps that payload, so a caller that has already proven the lease is not locked can
// treat the file as a known artifact instead of unknown content. Liveness must
// still come from the lock, never from the recorded process ID, because the
// system reuses process IDs.
func RecognizedLeaseContent(content []byte) bool {
	text := strings.TrimSuffix(string(content), "\n")
	if len(text) > 20 {
		return false
	}
	for _, character := range text {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}

func (l *Lease) Close() error {
	if l == nil {
		return nil
	}
	l.closeOnce.Do(func() {
		var errs []error
		if l.file != nil {
			if err := unlockLease(l.file); err != nil {
				errs = append(errs, err)
			}
			if err := l.file.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		if l.shared {
			l.closeErr = errors.Join(errs...)
			return
		}
		if err := os.Remove(l.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
		l.closeErr = errors.Join(errs...)
	})
	return l.closeErr
}

func DirectoryHasActiveLease(directory string, cleanStale bool) (bool, error) {
	entries, err := os.ReadDir(directory)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	active := false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), ".lease-") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		file, err := os.OpenFile(path, os.O_RDWR, 0)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		locked, lockErr := tryLockLease(file)
		if lockErr != nil {
			_ = file.Close()
			return false, lockErr
		}
		if !locked {
			active = true
			_ = file.Close()
			continue
		}
		unlockErr := unlockLease(file)
		closeErr := file.Close()
		if unlockErr != nil || closeErr != nil {
			return false, errors.Join(unlockErr, closeErr)
		}
		if cleanStale {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, err
			}
		}
	}
	return active, nil
}

func FileHasActiveLock(path string) (bool, error) {
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	locked, lockErr := tryLockLease(file)
	if lockErr != nil {
		_ = file.Close()
		return false, lockErr
	}
	if !locked {
		_ = file.Close()
		return true, nil
	}
	unlockErr := unlockLease(file)
	closeErr := file.Close()
	return false, errors.Join(unlockErr, closeErr)
}

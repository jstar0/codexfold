package vfs

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jstar0/codexfold/internal/storage"
)

type JournalRecord struct {
	OperationID string       `json:"operation_id"`
	SessionID   string       `json:"session_id"`
	Kind        string       `json:"kind"`
	Phase       string       `json:"phase"`
	At          string       `json:"at"`
	TempPath    string       `json:"temp_path,omitempty"`
	FinalPath   string       `json:"final_path,omitempty"`
	Candidate   SessionState `json:"candidate"`
	Native      NativeFile   `json:"native,omitempty"`
}

func journalPath(directory string) string { return filepath.Join(directory, "journal.jsonl") }

// appendJournal adds a record and makes sure that it survives a power failure.
// What it stands for goes on only after that, so a record that could not be
// written completely counts as never begun and leaves no trace.
func appendJournal(directory string, record JournalRecord) error {
	record.At = time.Now().UTC().Format(time.RFC3339Nano)
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode journal record: %w", err)
	}
	file, err := os.OpenFile(journalPath(directory), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open session journal: %w", err)
	}
	end, err := endOfWholeLines(file)
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("read the end of the session journal: %w", err)
	}
	if _, err := journalWrite(file, append(data, '\n'), end); err != nil {
		return errors.Join(fmt.Errorf("write session journal: %w", err), file.Truncate(end), file.Close())
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync session journal: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close session journal: %w", err)
	}
	return nil
}

// journalWrite is replaced only in fault-injection tests.
var journalWrite = (*os.File).WriteAt

// endOfWholeLines is where the next record goes. It cuts off a line that a
// crash or a full disk left unfinished.
func endOfWholeLines(file *os.File) (int64, error) {
	info, err := file.Stat()
	if err != nil || info.Size() == 0 {
		return 0, err
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, info.Size()-1); err != nil {
		return 0, err
	}
	if last[0] == '\n' {
		return info.Size(), nil
	}
	data, err := io.ReadAll(file)
	if err != nil {
		return 0, err
	}
	end := int64(len(storage.WholeLines(data)))
	return end, file.Truncate(end)
}

func readJournal(directory string) ([]JournalRecord, error) {
	data, err := os.ReadFile(journalPath(directory))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(bytes.NewReader(storage.WholeLines(data)))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	var records []JournalRecord
	for scanner.Scan() {
		var record JournalRecord
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			return nil, fmt.Errorf("decode session journal: %w", err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read session journal: %w", err)
	}
	return records, nil
}

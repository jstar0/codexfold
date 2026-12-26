package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A rollback that fails after it wrote the file must not make the next one
// refuse, and must never remove or accept a file it did not write.
func TestRollbackCopyIsRecognizedAndDiscarded(t *testing.T) {
	fixture := interruptedCanonicalMigrationFixture(t)
	defer fixture.resolver.Close()
	state := fixture.managed.State()
	path := filepath.Join(fixture.nativeRoot, "sessions", "rolled-back.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	target, err := fixture.managed.MaterializeCurrent(context.Background(), path, true)
	if err != nil {
		t.Fatal(err)
	}
	recognized := func() bool {
		t.Helper()
		same, err := isRollbackCopy(context.Background(), fixture.store, fixture.nativeRoot, path, state)
		if err != nil {
			t.Fatal(err)
		}
		return same
	}
	discard := func() {
		t.Helper()
		if err := discardRollbackCopy(fixture.store, state.SessionID, fixture.nativeRoot, target); err != nil {
			t.Fatal(err)
		}
	}
	if !recognized() {
		t.Fatal("the copy was not recognized")
	}
	if err := os.Truncate(path, target.Bytes-1); err != nil {
		t.Fatal(err)
	}
	if !recognized() {
		t.Fatal("the copy was not recognized after the session grew")
	}
	var changed []byte
	for what, contents := range map[string][]byte{
		"longer":    append(append([]byte(nil), fixture.source...), "written by Codex\n"...),
		"different": append([]byte("X"), fixture.source[1:]...),
		"empty":     nil,
	} {
		changed = contents
		if err := os.WriteFile(path, changed, 0o600); err != nil {
			t.Fatal(err)
		}
		if recognized() {
			t.Fatalf("a file with %s contents was taken for the copy", what)
		}
	}
	discard()
	if got, err := os.ReadFile(path); err != nil || string(got) != string(changed) {
		t.Fatalf("a file with other contents was removed: %v", err)
	}

	if target, err = fixture.managed.MaterializeCurrent(context.Background(), path, true); err != nil {
		t.Fatal(err)
	}
	if _, err := createRetirementRequest(fixture.store, state.SessionID, state.Generation, "/sessions/rolled-back.jsonl", target); err != nil {
		t.Fatal(err)
	}
	discard()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the copy went while a request still needs it: %v", err)
	}
	if err := clearRetirementControl(filepath.Join(fixture.store, "fs", "sessions", state.SessionID)); err != nil {
		t.Fatal(err)
	}
	discard()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the copy is still there: %v", err)
	}
}

package cli

import (
	"path/filepath"
	"testing"

	"github.com/jstar0/codexfold/internal/codex"
)

func TestParseEnrollmentWriterSnapshotBlocksWriteAndUpdateDescriptorsOnly(t *testing.T) {
	root := t.TempDir()
	sessions := []codex.Session{
		{ID: "read", RolloutPath: filepath.Join(root, "read.jsonl")},
		{ID: "write", RolloutPath: filepath.Join(root, "write.jsonl")},
		{ID: "update", RolloutPath: filepath.Join(root, "update.jsonl")},
	}
	output := []byte("p1\nf3\nar\nn" + sessions[0].RolloutPath + "\n" +
		"f4\naw\nn" + sessions[1].RolloutPath + "\n" +
		"f5\nau\nn" + sessions[2].RolloutPath + "\n")
	writers := parseEnrollmentWriterSnapshot(output, sessions)
	if writers["read"] || !writers["write"] || !writers["update"] {
		t.Fatalf("writer snapshot = %#v", writers)
	}
}

func TestParseEnrollmentWriterSnapshotBlocksEverySessionSharingAPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shared.jsonl")
	sessions := []codex.Session{{ID: "first", RolloutPath: path}, {ID: "second", RolloutPath: path}}
	writers := parseEnrollmentWriterSnapshot([]byte("p1\nf3\naw\nn"+path+"\n"), sessions)
	if !writers["first"] || !writers["second"] {
		t.Fatalf("shared-path writer snapshot = %#v", writers)
	}
}

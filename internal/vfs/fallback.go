package vfs

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func (s *Session) CreateCurrentNativeBacking(ctx context.Context, target string) (NativeFile, error) {
	return s.MaterializeCurrent(ctx, target, false)
}

// WriteRetainedBase writes only the base of this generation. The caller
// must discard the output on error and read later bytes from this handle.
// An older original cannot stand in for a compacted base or a writable copy.
func (h *ReadHandle) WriteRetainedBase(ctx context.Context, dst io.Writer) (int64, error) {
	state := h.session.State()
	store := filepath.Dir(filepath.Dir(filepath.Dir(h.session.directory)))
	name := filepath.Join("fs", "snapshots", state.SessionID, "native.jsonl")
	snapshot := state.NativeSnapshot
	if h.backing || state.Generation != h.generation || snapshot.Path != filepath.Join(store, name) ||
		snapshot.Bytes != h.baseBytes || snapshot.SHA256 != state.BaseSHA256 {
		return 0, errors.New("retained original does not describe the current base")
	}
	root, exists, err := openNativeRetirementStoreRoot(store, state.SessionID)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	if !exists {
		return 0, os.ErrNotExist
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	got, err := copyNativeRetirementFile(root, name, snapshot.Path, dst, h.baseBytes)
	if err != nil {
		return 0, err
	}
	if got != snapshot {
		return 0, errors.New("retained original differs from its recorded size or SHA-256")
	}
	return got.Bytes, ctx.Err()
}

package raft

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type persistentState struct {
	CurrentTerm uint64 `json:"current_term"`
	VotedFor    string `json:"voted_for"`
}

func loadState(dir string) (persistentState, error) {
	path := filepath.Join(dir, "raft.state")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return persistentState{}, nil
	}
	if err != nil {
		return persistentState{}, fmt.Errorf("raft: read state: %w", err)
	}
	var state persistentState
	if err := json.Unmarshal(data, &state); err != nil {
		return persistentState{}, fmt.Errorf("raft: decode state file %q: %w", path, err)
	}
	return state, nil
}

// saveState fsyncs a temporary state file and atomically replaces raft.state.
// A vote is never returned to a requester before this operation succeeds.
func saveState(dir string, state persistentState) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("raft: create state directory: %w", err)
	}
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("raft: encode state: %w", err)
	}
	path := filepath.Join(dir, "raft.state")
	temp := path + ".tmp"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("raft: create temporary state: %w", err)
	}
	n, err := file.Write(data)
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("raft: write temporary state: %w", err)
	}
	if n != len(data) {
		_ = file.Close()
		return fmt.Errorf("raft: write temporary state: %w", io.ErrShortWrite)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("raft: sync temporary state: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("raft: close temporary state: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("raft: replace state: %w", err)
	}
	return nil
}

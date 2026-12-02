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
	CommitIndex uint64 `json:"commit_index,omitempty"`
	LastApplied uint64 `json:"last_applied,omitempty"`
}

type Command struct {
	Operation string `json:"operation"`
	Key       string `json:"key"`
	Value     []byte `json:"value,omitempty"`
}

type LogEntry struct {
	Index   uint64  `json:"index"`
	Term    uint64  `json:"term"`
	Command Command `json:"command"`
}

const logFileName = "raft.log"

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

func loadLog(dir string) ([]LogEntry, error) {
	path := filepath.Join(dir, logFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("raft: read log: %w", err)
	}
	entries, err := decodeLog(data)
	if err != nil {
		return nil, fmt.Errorf("raft: decode log file %q: %w", path, err)
	}
	var previousTerm uint64
	for i, entry := range entries {
		if entry.Index == 0 || (i > 0 && entry.Index != entries[i-1].Index+1) || entry.Term == 0 || entry.Term < previousTerm || !validCommand(entry.Command) {
			return nil, fmt.Errorf("raft: invalid log entry at position %d", i+1)
		}
		previousTerm = entry.Term
	}
	return entries, nil
}

func validCommand(command Command) bool {
	if command.Operation == "noop" {
		return command.Key == "" && len(command.Value) == 0
	}
	if command.Key == "" || len(command.Key) > 64<<20 || len(command.Value) > 64<<20 || 17+len(command.Key)+len(command.Value) > 64<<20 {
		return false
	}
	if command.Operation != "set" && command.Operation != "delete" {
		return false
	}
	return command.Operation != "delete" || len(command.Value) == 0
}

// saveLog atomically replaces the small, uncompacted Raft log. This is
// intentionally simple for the initial replication milestone; snapshots and
// log compaction are a later step.
func saveLog(dir string, entries []LogEntry) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("raft: create log directory: %w", err)
	}
	data, err := encodeLog(entries)
	if err != nil {
		return fmt.Errorf("raft: encode log: %w", err)
	}
	return replaceFile(filepath.Join(dir, logFileName), data)
}

func replaceFile(path string, data []byte) error {
	temp := path + ".tmp"
	file, err := os.OpenFile(temp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("raft: create temporary log: %w", err)
	}
	n, err := file.Write(data)
	if err != nil {
		_ = file.Close()
		return fmt.Errorf("raft: write temporary log: %w", err)
	}
	if n != len(data) {
		_ = file.Close()
		return fmt.Errorf("raft: write temporary log: %w", io.ErrShortWrite)
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("raft: sync temporary log: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("raft: close temporary log: %w", err)
	}
	if err := os.Rename(temp, path); err != nil {
		return fmt.Errorf("raft: replace log: %w", err)
	}
	return nil
}

package raft

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRecoverInterruptedSnapshotInstall(t *testing.T) {
	dir := t.TempDir()
	s := Snapshot{Index: 5, Term: 3, Data: []byte("state at five")}
	if err := saveSnapshot(dir, s); err != nil {
		t.Fatal(err)
	}
	state := persistentState{CurrentTerm: 4, CommitIndex: 1, LastApplied: 1}
	var restored []byte
	cfg := Config{DataDir: dir, Restore: func(data []byte) error { restored = bytes.Clone(data); return nil }}
	// The previous on-disk log was still present at the point of failure.
	old := []LogEntry{{Index: 1, Term: 1}, {Index: 2, Term: 1}}
	_, tail, err := recoverSnapshot(cfg, &state, old)
	if err != nil || len(tail) != 0 || state.LastApplied != 5 || state.CommitIndex != 5 || !bytes.Equal(restored, s.Data) {
		t.Fatalf("recovery: %+v %v %v", state, tail, err)
	}
	got, err := loadState(dir)
	if err != nil || got != state {
		t.Fatalf("persisted recovery: %+v %v", got, err)
	}
	path := filepath.Join(dir, snapshotFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[24] ^= 1
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSnapshot(dir); err == nil {
		t.Fatal("accepted damaged state machine image")
	}
}

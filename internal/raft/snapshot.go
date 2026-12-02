package raft

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Snapshot names the exact committed prefix represented by a state-machine image.
type Snapshot struct {
	Index, Term uint64
	Data        []byte
}

const snapshotFile = "raft.snapshot"

func (n *Node) lastIndexLocked() uint64 { return n.snap.Index + uint64(len(n.log)) }

func (n *Node) termAtLocked(index uint64) uint64 {
	if index == n.snap.Index {
		return n.snap.Term
	}
	return n.log[index-n.snap.Index-1].Term
}

func saveSnapshot(dir string, s Snapshot) error {
	buf := append([]byte(nil), "NXSNAP01"...)
	buf = binary.BigEndian.AppendUint64(buf, s.Index)
	buf = binary.BigEndian.AppendUint64(buf, s.Term)
	buf = append(buf, s.Data...)
	sum := sha256.Sum256(buf)
	return replaceFile(filepath.Join(dir, snapshotFile), append(buf, sum[:]...))
}

func loadSnapshot(dir string) (Snapshot, error) {
	buf, err := os.ReadFile(filepath.Join(dir, snapshotFile))
	if errors.Is(err, os.ErrNotExist) {
		return Snapshot{}, nil
	}
	if err != nil {
		return Snapshot{}, err
	}
	if len(buf) < 24+sha256.Size || string(buf[:8]) != "NXSNAP01" {
		return Snapshot{}, errors.New("raft: invalid snapshot header")
	}
	body := buf[:len(buf)-sha256.Size]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], buf[len(body):]) {
		return Snapshot{}, errors.New("raft: snapshot checksum mismatch")
	}
	s := Snapshot{Index: binary.BigEndian.Uint64(body[8:]), Term: binary.BigEndian.Uint64(body[16:]), Data: body[24:]}
	if s.Index == 0 || s.Term == 0 {
		return Snapshot{}, errors.New("raft: invalid snapshot boundary")
	}
	return s, nil
}

// A crash between publishing the image and trimming the log leaves an older
// prefix on disk. Only retain a suffix whose boundary matches the image.
func snapshotSuffix(s Snapshot, entries []LogEntry) ([]LogEntry, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	first := entries[0].Index
	if first == s.Index+1 {
		return entries, nil
	}
	if first > s.Index+1 {
		return nil, errors.New("raft: gap after snapshot")
	}
	if s.Index < first {
		return nil, errors.New("raft: missing snapshot prefix")
	}
	i := s.Index - first
	if i >= uint64(len(entries)) || entries[i].Term != s.Term {
		return nil, nil
	}
	return entries[i+1:], nil
}

func recoverSnapshot(cfg Config, state *persistentState, entries []LogEntry) (Snapshot, []LogEntry, error) {
	s, err := loadSnapshot(cfg.DataDir)
	if err != nil {
		return s, nil, err
	}
	tail, err := snapshotSuffix(s, entries)
	if err != nil {
		return s, nil, err
	}
	if s.Index > 0 && (cfg.Restore == nil || s.Term > state.CurrentTerm) {
		return s, nil, errors.New("raft: cannot recover snapshot with current configuration or term")
	}
	if state.LastApplied < s.Index {
		if err := cfg.Restore(s.Data); err != nil {
			return s, nil, err
		}
		state.LastApplied = s.Index
		state.CommitIndex = max(state.CommitIndex, s.Index)
		if err := saveState(cfg.DataDir, *state); err != nil {
			return s, nil, err
		}
	}
	return s, tail, nil
}

func (n *Node) maybeCompactLocked() error {
	if n.cfg.SnapshotEvery == 0 || n.state.LastApplied-n.snap.Index < n.cfg.SnapshotEvery {
		return nil
	}
	data, err := n.cfg.Snapshot()
	if err != nil {
		return err
	}
	i := n.state.LastApplied
	s := Snapshot{Index: i, Term: n.termAtLocked(i), Data: data}
	return n.publishSnapshotLocked(s)
}

func (n *Node) publishSnapshotLocked(s Snapshot) error {
	tail, err := snapshotSuffix(s, n.log)
	if err != nil {
		return err
	}
	if err := saveSnapshot(n.cfg.DataDir, s); err != nil {
		return err
	}
	// From here recovery must finish this snapshot before serving requests.
	if err = saveLog(n.cfg.DataDir, tail); err == nil {
		err = n.cfg.Restore(s.Data)
	}
	if err == nil {
		n.state.CommitIndex = max(n.state.CommitIndex, s.Index)
		n.state.LastApplied = s.Index
		err = saveState(n.cfg.DataDir, n.state)
	}
	if err != nil {
		n.diskFault = fmt.Errorf("raft: restart required after snapshot publication: %w", err)
		n.lastError = n.diskFault.Error()
		n.role = Follower
		n.leaderID = ""
		return n.diskFault
	}
	n.snap = s
	n.log = append([]LogEntry(nil), tail...)
	n.traceLocked("snapshot.published", "", s.Index, 0)
	return nil
}

func (n *Node) installSnapshotLocked(r AppendEntriesRequest) (AppendEntriesResponse, error) {
	s := r.Snapshot
	reply := AppendEntriesResponse{Term: n.state.CurrentTerm}
	if n.cfg.Restore == nil || s.Index == 0 || s.Term == 0 || s.Term > r.Term || s.Index > r.LeaderCommit {
		return reply, errors.New("raft: invalid install snapshot request")
	}
	if s.Index > n.state.CommitIndex {
		if err := n.publishSnapshotLocked(*s); err != nil {
			return reply, err
		}
	}
	n.signalElectionReset()
	reply.Success = true
	reply.MatchIndex = s.Index
	return reply, nil
}

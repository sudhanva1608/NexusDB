package storage

import (
	"errors"

	"github.com/nexusdb/nexusdb/internal/raft"
)

// ReplicatedStore routes mutations through a Raft proposer while serving reads
// from the local persistent state machine. The apply callback given to Raft
// must target the underlying PersistentStore directly, never this wrapper.
type ReplicatedStore struct {
	local    *PersistentStore
	proposer *raft.Node
	term     uint64
}

func NewReplicated(local *PersistentStore, proposer *raft.Node) (*ReplicatedStore, error) {
	if local == nil || proposer == nil {
		return nil, errors.New("storage: replicated store requires local storage and a Raft proposer")
	}
	return &ReplicatedStore{local: local, proposer: proposer}, nil
}

func (s *ReplicatedStore) ReadBarrier() error { return s.proposer.ReadBarrier() }

// AppliedState is the serving leader's durable progress after a statement.
// The indexes describe the applied prefix and may include other log entries.
type AppliedState struct {
	Node      string `json:"node"`
	Term      uint64 `json:"term"`
	Committed uint64 `json:"commit_index"`
	Applied   uint64 `json:"applied_index"`
}

func (s *ReplicatedStore) AppliedState() *AppliedState {
	status := s.proposer.Status()
	if s.term == 0 || status.Term != s.term || status.Role != raft.Leader {
		return nil
	}
	return &AppliedState{Node: status.ID, Term: s.term, Committed: status.CommitIndex, Applied: status.LastApplied}
}

// BeginStatement binds validation, mutation proposals and final read results
// to the same leadership epoch. A follower may apply a new leader's entries
// while a local scan is running, so the executor checks finish before return.
func (s *ReplicatedStore) BeginStatement() (KeyValue, func() error, error) {
	term := s.proposer.LeaderTerm()
	if term == 0 {
		return nil, nil, raft.ErrNotLeader
	}
	if err := s.proposer.ProposeInTerm(term, raft.Command{Operation: "noop"}); err != nil {
		return nil, nil, err
	}
	view := *s
	view.term = term
	return &view, func() error {
		if s.proposer.LeaderTerm() != term {
			return raft.ErrNotLeader
		}
		return nil
	}, nil
}

func (s *ReplicatedStore) Set(key string, value []byte) error {
	if key == "" {
		return ErrEmptyKey
	}
	return s.proposer.ProposeInTerm(s.term, raft.Command{Operation: "set", Key: key, Value: clone(value)})
}

func (s *ReplicatedStore) Get(key string) ([]byte, bool, error) { return s.local.Get(key) }

func (s *ReplicatedStore) Delete(key string) (bool, error) {
	if key == "" {
		return false, ErrEmptyKey
	}
	_, exists, err := s.local.Get(key)
	if err != nil {
		return false, err
	}
	if err := s.proposer.ProposeInTerm(s.term, raft.Command{Operation: "delete", Key: key}); err != nil {
		return false, err
	}
	return exists, nil
}

func (s *ReplicatedStore) Exists(key string) (bool, error) { return s.local.Exists(key) }
func (s *ReplicatedStore) Keys(prefix string) []string     { return s.local.Keys(prefix) }
func (s *ReplicatedStore) Len() int                        { return s.local.Len() }

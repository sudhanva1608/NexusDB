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
	proposer interface {
		Propose(raft.Command) error
		ReadBarrier() error
	}
}

func NewReplicated(local *PersistentStore, proposer interface {
	Propose(raft.Command) error
	ReadBarrier() error
}) (*ReplicatedStore, error) {
	if local == nil || proposer == nil {
		return nil, errors.New("storage: replicated store requires local storage and a Raft proposer")
	}
	return &ReplicatedStore{local: local, proposer: proposer}, nil
}

func (s *ReplicatedStore) ReadBarrier() error { return s.proposer.ReadBarrier() }

func (s *ReplicatedStore) Set(key string, value []byte) error {
	if key == "" {
		return ErrEmptyKey
	}
	return s.proposer.Propose(raft.Command{Operation: "set", Key: key, Value: clone(value)})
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
	if err := s.proposer.Propose(raft.Command{Operation: "delete", Key: key}); err != nil {
		return false, err
	}
	return exists, nil
}

func (s *ReplicatedStore) Exists(key string) (bool, error) { return s.local.Exists(key) }
func (s *ReplicatedStore) Keys(prefix string) []string     { return s.local.Keys(prefix) }
func (s *ReplicatedStore) Len() int                        { return s.local.Len() }

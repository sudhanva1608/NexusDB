package storage

import (
	"fmt"
	"sync"

	"github.com/nexusdb/nexusdb/internal/wal"
)

// PersistentStore applies a synced WAL before changing its in-memory index.
// The WAL is the durable source of truth; the map is rebuilt from it on open.
type PersistentStore struct {
	mu     sync.Mutex
	store  *Store
	log    *wal.Log
	closed bool
}

// OpenPersistent opens the WAL in dir and replays its entries into a fresh
// in-memory index. The directory is created with owner-only permissions when
// it does not already exist.
func OpenPersistent(dir string) (*PersistentStore, error) {
	log, entries, err := wal.Open(dir)
	if err != nil {
		return nil, err
	}
	store := New()
	for _, entry := range entries {
		switch entry.Op {
		case wal.OpSet:
			err = store.Set(entry.Key, entry.Value)
		case wal.OpDelete:
			_, err = store.Delete(entry.Key)
		default:
			err = fmt.Errorf("storage: unsupported WAL operation %d", entry.Op)
		}
		if err != nil {
			_ = log.Close()
			return nil, fmt.Errorf("storage: replay sequence %d: %w", entry.Sequence, err)
		}
	}
	return &PersistentStore{store: store, log: log}, nil
}

func (s *PersistentStore) Set(key string, value []byte) error {
	if key == "" {
		return ErrEmptyKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return wal.ErrClosed
	}
	if _, err := s.log.Append(wal.OpSet, key, value); err != nil {
		return err
	}
	return s.store.Set(key, value)
}

func (s *PersistentStore) Get(key string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, ErrEmptyKey
	}
	return s.store.Get(key)
}

func (s *PersistentStore) Delete(key string) (bool, error) {
	if key == "" {
		return false, ErrEmptyKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false, wal.ErrClosed
	}
	exists, err := s.store.Exists(key)
	if err != nil {
		return false, err
	}
	if _, err := s.log.Append(wal.OpDelete, key, nil); err != nil {
		return false, err
	}
	if _, err := s.store.Delete(key); err != nil {
		return false, err
	}
	return exists, nil
}

func (s *PersistentStore) Exists(key string) (bool, error) {
	if key == "" {
		return false, ErrEmptyKey
	}
	return s.store.Exists(key)
}

func (s *PersistentStore) Keys(prefix string) []string { return s.store.Keys(prefix) }

func (s *PersistentStore) Len() int { return s.store.Len() }

func (s *PersistentStore) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, wal.ErrClosed
	}
	return wal.Snapshot(s.store.values), nil
}

func (s *PersistentStore) Restore(data []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return wal.ErrClosed
	}
	values, err := s.log.Restore(data)
	if err != nil {
		return err
	}
	s.store.mu.Lock()
	s.store.values = values
	s.store.mu.Unlock()
	return nil
}

func (s *PersistentStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.log.Close()
}

// Package storage contains the in-memory state machine used by NexusDB.
// Durable storage and WAL replay are introduced in a later milestone.
package storage

import (
	"errors"
	"sort"
	"sync"
)

var (
	// ErrEmptyKey is returned when an operation is given an empty key.
	ErrEmptyKey = errors.New("storage: key must not be empty")
)

// Store is a concurrency-safe in-memory key-value state machine. Values are
// copied on both ingress and egress so callers cannot mutate stored state
// without taking the store lock.
type Store struct {
	mu     sync.RWMutex
	values map[string][]byte
}

// KeyValue is the state-machine interface shared by SQL and native commands.
type KeyValue interface {
	Set(string, []byte) error
	Get(string) ([]byte, bool, error)
	Delete(string) (bool, error)
	Keys(string) []string
}

// New creates an empty Store.
func New() *Store {
	return &Store{values: make(map[string][]byte)}
}

// Set atomically replaces the value associated with key. The value may be
// empty; keys may not.
func (s *Store) Set(key string, value []byte) error {
	if key == "" {
		return ErrEmptyKey
	}
	copyOfValue := clone(value)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[key] = copyOfValue
	return nil
}

// Get returns a copy of the value and whether key exists.
func (s *Store) Get(key string) ([]byte, bool, error) {
	if key == "" {
		return nil, false, ErrEmptyKey
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	value, ok := s.values[key]
	if !ok {
		return nil, false, nil
	}
	return clone(value), true, nil
}

// Delete removes key and reports whether it existed. Repeated deletion is
// safe and returns false after the first successful removal.
func (s *Store) Delete(key string) (bool, error) {
	if key == "" {
		return false, ErrEmptyKey
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, existed := s.values[key]
	delete(s.values, key)
	return existed, nil
}

// Exists reports whether key is present.
func (s *Store) Exists(key string) (bool, error) {
	if key == "" {
		return false, ErrEmptyKey
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.values[key]
	return ok, nil
}

// Keys returns matching keys in lexical order. An empty prefix matches all
// keys. Sorting makes scans deterministic across replicas and test runs.
func (s *Store) Keys(prefix string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0)
	for key := range s.values {
		if len(prefix) <= len(key) && key[:len(prefix)] == prefix {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

// Len returns the number of keys currently stored.
func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.values)
}

func clone(value []byte) []byte {
	if value == nil {
		return nil
	}
	out := make([]byte, len(value))
	copy(out, value)
	return out
}

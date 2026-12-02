package wal

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Snapshot serializes live keys into a fresh WAL that can be opened with Open.
func Snapshot(values map[string][]byte) []byte {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var data []byte
	for i, k := range keys {
		data = append(data, encode(Entry{Sequence: uint64(i + 1), Op: OpSet, Key: k, Value: values[k]})...)
	}
	return data
}

// Restore verifies the replacement while the previous WAL is still open.
// If publication or reopening fails after closing the old handle, the caller
// must reopen the store before issuing any further writes.
func (l *Log) Restore(data []byte) (map[string][]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil, ErrClosed
	}
	if l.failed {
		return nil, ErrFailed
	}
	tmp, err := os.CreateTemp(filepath.Dir(l.path), ".wal-snapshot-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := writeFull(tmp, data); err != nil {
		return nil, err
	}
	entries, end, seq, err := recoverFile(tmp)
	if err != nil {
		return nil, err
	}
	if end != int64(len(data)) {
		return nil, fmt.Errorf("wal: incomplete snapshot")
	}
	values := make(map[string][]byte, len(entries))
	for _, e := range entries {
		if _, duplicate := values[e.Key]; duplicate || e.Op != OpSet {
			return nil, fmt.Errorf("wal: invalid snapshot record %d", e.Sequence)
		}
		values[e.Key] = e.Value
	}
	if err := tmp.Sync(); err != nil {
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	l.failed = true
	if err := l.file.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp.Name(), l.path); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(l.path, os.O_RDWR|os.O_APPEND, 0600)
	if err != nil {
		return nil, err
	}
	l.file, l.sequence, l.failed = file, seq, false
	return values, nil
}

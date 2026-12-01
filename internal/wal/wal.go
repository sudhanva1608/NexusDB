// Package wal implements NexusDB's append-only write-ahead log.
package wal

import (
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sync"
)

const (
	logFileName  = "nexus.wal"
	maxRecord    = 64 << 20
	headerSize   = 4
	checksumSize = 4
)

var (
	ErrCorrupt = errors.New("wal: corrupt log")
	ErrClosed  = errors.New("wal: log is closed")
	ErrFailed  = errors.New("wal: log is unusable after an I/O failure")
)

type Op byte

const (
	OpSet    Op = 1
	OpDelete Op = 2
)

type Entry struct {
	Sequence uint64
	Op       Op
	Key      string
	Value    []byte
}

// Log serializes append and replay operations for a single WAL file.
type Log struct {
	mu       sync.Mutex
	file     *os.File
	path     string
	sequence uint64
	closed   bool
	failed   bool
}

// Open opens (or creates) the WAL under dir, truncating only an incomplete
// final frame. Complete records with invalid structure or checksums are
// reported as corruption and are never silently discarded.
func Open(dir string) (*Log, []Entry, error) {
	if dir == "" {
		return nil, nil, errors.New("wal: directory must not be empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, fmt.Errorf("wal: create directory: %w", err)
	}
	path := filepath.Join(dir, logFileName)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("wal: open %q: %w", path, err)
	}
	log := &Log{file: file, path: path}
	entries, offset, sequence, err := recoverFile(file)
	if err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
	}
	if err := file.Truncate(offset); err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("wal: truncate incomplete tail: %w", err)
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		_ = file.Close()
		return nil, nil, fmt.Errorf("wal: seek to end: %w", err)
	}
	log.sequence = sequence
	return log, entries, nil
}

// Append writes and syncs an entry before returning. Any I/O error poisons the
// log so later appends cannot accidentally follow a partial frame.
func (l *Log) Append(op Op, key string, value []byte) (uint64, error) {
	if key == "" {
		return 0, errors.New("wal: key must not be empty")
	}
	if op != OpSet && op != OpDelete {
		return 0, fmt.Errorf("wal: unsupported operation %d", op)
	}
	if op == OpDelete && len(value) != 0 {
		return 0, errors.New("wal: delete entry cannot carry a value")
	}
	if len(key) > maxRecord || len(value) > maxRecord || 17+len(key)+len(value) > maxRecord {
		return 0, fmt.Errorf("wal: record exceeds %d bytes", maxRecord)
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return 0, ErrClosed
	}
	if l.failed {
		return 0, ErrFailed
	}
	entry := Entry{Sequence: l.sequence + 1, Op: op, Key: key, Value: clone(value)}
	frame := encode(entry)
	if err := writeFull(l.file, frame); err != nil {
		l.failed = true
		return 0, fmt.Errorf("wal: append: %w", err)
	}
	if err := l.file.Sync(); err != nil {
		l.failed = true
		return 0, fmt.Errorf("wal: sync: %w", err)
	}
	l.sequence = entry.Sequence
	return entry.Sequence, nil
}

// Close syncs and closes the log. It is safe to call more than once.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	if err := l.file.Sync(); err != nil {
		_ = l.file.Close()
		return fmt.Errorf("wal: sync on close: %w", err)
	}
	if err := l.file.Close(); err != nil {
		return fmt.Errorf("wal: close: %w", err)
	}
	return nil
}

func (l *Log) Path() string { return l.path }

func recoverFile(file *os.File) ([]Entry, int64, uint64, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, 0, 0, err
	}
	var entries []Entry
	var offset int64
	var lastSequence uint64
	for {
		var header [headerSize]byte
		n, err := io.ReadFull(file, header[:])
		if err == io.EOF && n == 0 {
			return entries, offset, lastSequence, nil
		}
		if err == io.ErrUnexpectedEOF {
			return entries, offset, lastSequence, nil
		}
		if err != nil {
			return nil, offset, 0, err
		}
		length := binary.BigEndian.Uint32(header[:])
		if length < 17 || length > maxRecord {
			return nil, offset, 0, fmt.Errorf("invalid record length %d at offset %d", length, offset)
		}
		payload := make([]byte, int(length))
		if _, err := io.ReadFull(file, payload); err == io.EOF || err == io.ErrUnexpectedEOF {
			return entries, offset, lastSequence, nil
		} else if err != nil {
			return nil, offset, 0, err
		}
		var checksum [checksumSize]byte
		if _, err := io.ReadFull(file, checksum[:]); err == io.EOF || err == io.ErrUnexpectedEOF {
			return entries, offset, lastSequence, nil
		} else if err != nil {
			return nil, offset, 0, err
		}
		wantCRC := binary.BigEndian.Uint32(checksum[:])
		if gotCRC := crc32.ChecksumIEEE(payload); gotCRC != wantCRC {
			return nil, offset, 0, fmt.Errorf("checksum mismatch at offset %d", offset)
		}
		entry, err := decode(payload)
		if err != nil {
			return nil, offset, 0, fmt.Errorf("invalid record at offset %d: %w", offset, err)
		}
		if entry.Sequence != lastSequence+1 {
			return nil, offset, 0, fmt.Errorf("non-contiguous sequence %d at offset %d after %d", entry.Sequence, offset, lastSequence)
		}
		entries = append(entries, entry)
		lastSequence = entry.Sequence
		offset += int64(headerSize) + int64(length) + checksumSize
	}
}

func encode(entry Entry) []byte {
	payload := make([]byte, 17+len(entry.Key)+len(entry.Value))
	binary.BigEndian.PutUint64(payload[0:8], entry.Sequence)
	payload[8] = byte(entry.Op)
	binary.BigEndian.PutUint32(payload[9:13], uint32(len(entry.Key)))
	binary.BigEndian.PutUint32(payload[13:17], uint32(len(entry.Value)))
	copy(payload[17:], entry.Key)
	copy(payload[17+len(entry.Key):], entry.Value)
	frame := make([]byte, headerSize+len(payload)+checksumSize)
	binary.BigEndian.PutUint32(frame[:headerSize], uint32(len(payload)))
	copy(frame[headerSize:], payload)
	binary.BigEndian.PutUint32(frame[headerSize+len(payload):], crc32.ChecksumIEEE(payload))
	return frame
}

func decode(payload []byte) (Entry, error) {
	if len(payload) < 17 {
		return Entry{}, errors.New("payload is too short")
	}
	keyLen := uint64(binary.BigEndian.Uint32(payload[9:13]))
	valueLen := uint64(binary.BigEndian.Uint32(payload[13:17]))
	if keyLen+valueLen != uint64(len(payload)-17) || keyLen == 0 {
		return Entry{}, errors.New("invalid key/value lengths")
	}
	entry := Entry{
		Sequence: binary.BigEndian.Uint64(payload[0:8]),
		Op:       Op(payload[8]),
		Key:      string(payload[17 : 17+keyLen]),
		Value:    clone(payload[17+keyLen:]),
	}
	if entry.Sequence == 0 || (entry.Op != OpSet && entry.Op != OpDelete) {
		return Entry{}, errors.New("invalid sequence or operation")
	}
	if entry.Op == OpDelete && len(entry.Value) != 0 {
		return Entry{}, errors.New("delete entry contains a value")
	}
	return entry, nil
}

func writeFull(file *os.File, data []byte) error {
	for len(data) > 0 {
		n, err := file.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func clone(value []byte) []byte {
	if value == nil {
		return nil
	}
	out := make([]byte, len(value))
	copy(out, value)
	return out
}

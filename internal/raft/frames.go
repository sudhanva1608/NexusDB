package raft

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
)

// A count in the checksummed header makes truncation at a frame boundary
// detectable. A published file must be complete because saveLog uses rename.
const logMagic = "NXRAFT01"

func encodeLog(entries []LogEntry) ([]byte, error) {
	out := append([]byte(nil), logMagic...)
	out = binary.BigEndian.AppendUint64(out, uint64(len(entries)))
	out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out))
	for _, entry := range entries {
		payload, err := json.Marshal(entry)
		if err != nil {
			return nil, err
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(payload)))
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(payload))
		out = append(out, payload...)
	}
	return out, nil
}

func decodeLog(data []byte) ([]LogEntry, error) {
	if !bytes.HasPrefix(data, []byte(logMagic)) {
		// Legacy nodes wrote a JSON array (or null for the empty log).
		var entries []LogEntry
		err := json.Unmarshal(data, &entries)
		return entries, err
	}
	if len(data) < 20 || binary.BigEndian.Uint32(data[16:20]) != crc32.ChecksumIEEE(data[:16]) {
		return nil, errors.New("invalid Raft log header")
	}
	count := binary.BigEndian.Uint64(data[8:16])
	data = data[20:]
	var entries []LogEntry
	for i := uint64(0); i < count; i++ {
		if len(data) < 8 {
			return nil, fmt.Errorf("incomplete Raft frame %d", i+1)
		}
		length := binary.BigEndian.Uint32(data)
		sum := binary.BigEndian.Uint32(data[4:])
		data = data[8:]
		if uint64(length) > uint64(len(data)) || crc32.ChecksumIEEE(data[:length]) != sum {
			return nil, fmt.Errorf("damaged Raft frame %d", i+1)
		}
		var entry LogEntry
		if err := json.Unmarshal(data[:length], &entry); err != nil {
			return nil, fmt.Errorf("decode Raft frame %d: %w", i+1, err)
		}
		entries = append(entries, entry)
		data = data[length:]
	}
	if len(data) != 0 {
		return nil, errors.New("trailing data after Raft log")
	}
	return entries, nil
}

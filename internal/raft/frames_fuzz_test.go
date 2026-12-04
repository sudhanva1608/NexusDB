package raft

import (
	"bytes"
	"testing"
)

func FuzzDecodeLog(f *testing.F) {
	seed, _ := encodeLog([]LogEntry{{Index: 1, Term: 1, Command: Command{Operation: "set", Key: "k", Value: []byte("value")}}})
	for _, data := range [][]byte{nil, []byte("null"), []byte("[]"), []byte(logMagic), seed, seed[:len(seed)-1]} {
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 1<<20 {
			return
		}
		entries, err := decodeLog(data)
		if err != nil {
			return
		}
		encoded, err := encodeLog(entries)
		if err != nil {
			t.Fatal(err)
		}
		reopened, err := decodeLog(encoded)
		if err != nil {
			t.Fatalf("could not reopen accepted log: %v", err)
		}
		again, err := encodeLog(reopened)
		if err != nil || !bytes.Equal(encoded, again) {
			t.Fatalf("unstable log encoding: %v", err)
		}
	})
}

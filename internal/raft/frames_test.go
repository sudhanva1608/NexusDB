package raft

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRaftFramesDetectDamageAndTruncation(t *testing.T) {
	entries := []LogEntry{{1, 2, Command{Operation: "noop"}}, {2, 2, Command{Operation: "set", Key: "a", Value: []byte{0, 255}}}}
	wire, err := encodeLog(entries)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodeLog(wire)
	if err != nil || !reflect.DeepEqual(got, entries) {
		t.Fatalf("roundtrip = %v, %v", got, err)
	}
	for i := range wire {
		if _, err := decodeLog(wire[:i]); err == nil {
			t.Fatalf("accepted truncation at %d", i)
		}
		bad := bytes.Clone(wire)
		bad[i] ^= 0x40
		if _, err := decodeLog(bad); err == nil {
			t.Fatalf("accepted damage at %d", i)
		}
	}
	if _, err := decodeLog(append(wire, 0)); err == nil {
		t.Fatal("accepted trailing data")
	}
}

func TestLegacyRaftLogUpgrade(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, logFileName)
	want := []LogEntry{{1, 1, Command{Operation: "noop"}}}
	old, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, old, 0600); err != nil {
		t.Fatal(err)
	}
	got, err := loadLog(dir)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("legacy load = %v, %v", got, err)
	}
	if err := saveLog(dir, got); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.HasPrefix(data, []byte(logMagic)) {
		t.Fatalf("upgrade did not publish framed log: %v", err)
	}
	got, err = loadLog(dir)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatalf("upgraded load = %v, %v", got, err)
	}
}

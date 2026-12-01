package wal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestAppendAndReplay(t *testing.T) {
	dir := t.TempDir()
	log, entries, err := Open(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("Open() = entries %v, err %v", entries, err)
	}
	if seq, err := log.Append(OpSet, "a", []byte("one")); err != nil || seq != 1 {
		t.Fatalf("Append() = %d, %v; want 1, nil", seq, err)
	}
	if seq, err := log.Append(OpDelete, "b", nil); err != nil || seq != 2 {
		t.Fatalf("Append() = %d, %v; want 2, nil", seq, err)
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	log, entries, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if len(entries) != 2 || entries[0].Sequence != 1 || entries[0].Op != OpSet || entries[0].Key != "a" || string(entries[0].Value) != "one" || entries[1].Op != OpDelete {
		t.Fatalf("replayed entries = %#v", entries)
	}
}

func TestOpenTruncatesIncompleteTrailingFrame(t *testing.T) {
	dir := t.TempDir()
	log, _, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Append(OpSet, "kept", []byte("v")); err != nil {
		t.Fatal(err)
	}
	path := log.Path()
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte{0, 0, 0, 24, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	log, entries, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	if len(entries) != 1 || entries[0].Key != "kept" {
		t.Fatalf("replayed entries = %#v; want prior complete entry only", entries)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(len(encode(Entry{Sequence: 1, Op: OpSet, Key: "kept", Value: []byte("v")}))) {
		t.Fatalf("recovered WAL size = %d; incomplete suffix was not truncated", info.Size())
	}
}

func TestOpenReportsCompleteCorruptRecord(t *testing.T) {
	dir := t.TempDir()
	log, _, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Append(OpSet, "k", []byte("v")); err != nil {
		t.Fatal(err)
	}
	path := log.Path()
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 0xff
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Open(dir); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open(corrupt) error = %v; want ErrCorrupt", err)
	}
}

func TestAppendValidationAndClosedLog(t *testing.T) {
	log, _, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := log.Append(OpSet, "", nil); err == nil {
		t.Fatal("Append accepted empty key")
	}
	if _, err := log.Append(Op(99), "k", nil); err == nil {
		t.Fatal("Append accepted unknown operation")
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := log.Append(OpSet, "k", nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Append after Close() error = %v; want ErrClosed", err)
	}
}

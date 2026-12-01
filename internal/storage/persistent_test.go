package storage

import (
	"errors"
	"testing"

	"github.com/nexusdb/nexusdb/internal/wal"
)

func TestPersistentStoreSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("persisted", []byte("value")); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("empty", []byte{}); err != nil {
		t.Fatal(err)
	}
	if deleted, err := s.Delete("gone"); err != nil || deleted {
		t.Fatalf("Delete(missing) = %v, %v; want false, nil", deleted, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, ok, err := s.Get("persisted")
	if err != nil || !ok || string(got) != "value" {
		t.Fatalf("Get(persisted) = %q, %v, %v", got, ok, err)
	}
	if _, ok, err := s.Get("empty"); err != nil || !ok {
		t.Fatalf("Get(empty) exists=%v err=%v", ok, err)
	}
}

func TestPersistentStoreDeletionSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("key", []byte("value")); err != nil {
		t.Fatal(err)
	}
	if deleted, err := s.Delete("key"); err != nil || !deleted {
		t.Fatalf("Delete() = %v, %v", deleted, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, ok, err := s.Get("key"); err != nil || ok {
		t.Fatalf("Get after reopened delete exists=%v err=%v", ok, err)
	}
}

func TestPersistentStoreRejectsEmptyKeysAndClosedWrites(t *testing.T) {
	s, err := OpenPersistent(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("", nil); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Set(empty key) = %v; want ErrEmptyKey", err)
	}
	if _, err := s.Delete(""); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Delete(empty key) = %v; want ErrEmptyKey", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Set("key", nil); !errors.Is(err, wal.ErrClosed) {
		t.Fatalf("Set after Close() = %v", err)
	}
}

package storage

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestStoreBasicOperations(t *testing.T) {
	s := New()
	if err := s.Set("student:101", []byte("Rahul")); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get("student:101")
	if err != nil || !ok || string(got) != "Rahul" {
		t.Fatalf("Get() = %q, %v, %v; want Rahul, true, nil", got, ok, err)
	}
	if exists, err := s.Exists("student:101"); err != nil || !exists {
		t.Fatalf("Exists() = %v, %v; want true, nil", exists, err)
	}
	if deleted, err := s.Delete("student:101"); err != nil || !deleted {
		t.Fatalf("Delete() = %v, %v; want true, nil", deleted, err)
	}
	if deleted, err := s.Delete("student:101"); err != nil || deleted {
		t.Fatalf("second Delete() = %v, %v; want false, nil", deleted, err)
	}
	if _, ok, err := s.Get("student:101"); err != nil || ok {
		t.Fatalf("Get after delete = exists %v, err %v; want false, nil", ok, err)
	}
}

func TestStoreCopiesValues(t *testing.T) {
	s := New()
	input := []byte("original")
	if err := s.Set("k", input); err != nil {
		t.Fatal(err)
	}
	input[0] = 'X'
	got, _, err := s.Get("k")
	if err != nil {
		t.Fatal(err)
	}
	got[0] = 'Y'
	gotAgain, _, _ := s.Get("k")
	if string(gotAgain) != "original" {
		t.Fatalf("stored value was mutated through an alias: %q", gotAgain)
	}
}

func TestStoreAllowsEmptyValue(t *testing.T) {
	s := New()
	if err := s.Set("empty", []byte{}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Get("empty")
	if err != nil || !ok || len(got) != 0 {
		t.Fatalf("Get(empty value) = %v, %v, %v", got, ok, err)
	}
}

func TestStoreRejectsEmptyKey(t *testing.T) {
	s := New()
	if err := s.Set("", []byte("v")); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Set(empty key) error = %v; want ErrEmptyKey", err)
	}
	if _, _, err := s.Get(""); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Get(empty key) error = %v; want ErrEmptyKey", err)
	}
	if _, err := s.Delete(""); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Delete(empty key) error = %v; want ErrEmptyKey", err)
	}
	if _, err := s.Exists(""); !errors.Is(err, ErrEmptyKey) {
		t.Fatalf("Exists(empty key) error = %v; want ErrEmptyKey", err)
	}
}

func TestStoreKeysPrefixSorted(t *testing.T) {
	s := New()
	for _, key := range []string{"b:2", "a:2", "a:1", "z"} {
		if err := s.Set(key, nil); err != nil {
			t.Fatal(err)
		}
	}
	got := s.Keys("a:")
	want := []string{"a:1", "a:2"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Keys(prefix) = %v; want %v", got, want)
	}
	if got := s.Keys(""); len(got) != 4 {
		t.Fatalf("Keys(all) returned %d keys; want 4", len(got))
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	s := New()
	const workers, perWorker = 8, 100
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				key := fmt.Sprintf("%d:%d", worker, i)
				if err := s.Set(key, []byte(key)); err != nil {
					t.Errorf("Set(%q): %v", key, err)
					return
				}
				if _, _, err := s.Get(key); err != nil {
					t.Errorf("Get(%q): %v", key, err)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	if got, want := s.Len(), workers*perWorker; got != want {
		t.Fatalf("Len() = %d; want %d", got, want)
	}
}

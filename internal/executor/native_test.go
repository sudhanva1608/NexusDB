package executor

import (
	"fmt"
	"sync"
	"testing"

	"github.com/nexusdb/nexusdb/internal/storage"
)

func TestNativeNamespacePagingAndRecovery(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { store.Close() }()
	e := New(store)
	if _, err := e.Execute("CREATE TABLE t (id INT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	value := "a value with spaces"
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := e.ExecuteNative(NativeRequest{Operation: "SET", Key: fmt.Sprintf("p%d", i), Value: &value}); err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	for _, key := range []string{schemaPrefix + "t", "p0"} {
		if _, err := e.ExecuteNative(NativeRequest{Operation: "DELETE", Key: key}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	e = New(store)
	get := func(req NativeRequest) Result {
		t.Helper()
		r, err := e.ExecuteNative(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	rows := get(NativeRequest{Operation: "KEYS", Key: "p", After: "p1", Limit: 2}).Rows
	if len(rows) != 2 || rows[0][0] != "p2" || rows[1][0] != "p3" {
		t.Fatal(rows)
	}
	if get(NativeRequest{Operation: "EXISTS", Key: "p0"}).Rows[0][0] != false {
		t.Fatal("deleted key survived")
	}
	if get(NativeRequest{Operation: "GET", Key: "p4"}).Rows[0][1] != value {
		t.Fatal("value lost")
	}
	if _, err := e.Execute("DESCRIBE t"); err != nil {
		t.Fatal(err)
	}
	for _, req := range []NativeRequest{{Operation: "GET"}, {Operation: "SET", Key: "p4"}, {Operation: "KEYS", Limit: -1}, {Operation: "INVALID", Key: "p4"}} {
		if _, err := e.ExecuteNative(req); err == nil {
			t.Fatalf("accepted %#v", req)
		}
	}
}

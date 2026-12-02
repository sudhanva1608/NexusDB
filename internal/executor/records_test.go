package executor

import (
	"errors"
	"fmt"
	"testing"

	"github.com/nexusdb/nexusdb/internal/storage"
)

func TestRecordCursorFiltersAndExactValues(t *testing.T) {
	e := New(storage.New())
	for _, sql := range []string{"CREATE TABLE t (id TEXT PRIMARY KEY, num INT, note TEXT)", "INSERT INTO t VALUES ('', 9007199254740993, NULL)", "INSERT INTO t VALUES ('a', 3, 'blue')", "INSERT INTO t VALUES ('b', 4, 'Blue')", "INSERT INTO t VALUES ('c', 5, '')"} {
		if _, err := e.Execute(sql); err != nil {
			t.Fatal(err)
		}
	}
	req := RecordRequest{Table: "t", Operation: "list", Limit: 1}
	first, err := e.Records(req)
	if err != nil || len(first.Rows) != 1 || first.Next == "" {
		t.Fatal(first, err)
	}
	row := first.Rows[0]
	if *row.Fields["id"] != "" || *row.Fields["num"] != "9007199254740993" || row.Fields["note"] != nil {
		t.Fatalf("%+v", row.Fields)
	}
	if _, err := e.Records(RecordRequest{Table: "t", Operation: "delete", ID: row.ID, Version: row.Version}); err != nil {
		t.Fatal(err)
	}
	req.After = first.Next
	req.Search = "BLUE"
	first, err = e.Records(req)
	if err != nil || len(first.Rows) != 1 || first.Next == "" {
		t.Fatal(first, err)
	}
	req.After = first.Next
	last, err := e.Records(req)
	if err != nil || len(last.Rows) != 1 || last.Next != "" || first.Rows[0].ID == last.Rows[0].ID {
		t.Fatal(last, err)
	}
}

func TestRecordUpdatesConflictAndPersist(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	e := New(store)
	if _, err := e.Execute("CREATE TABLE t (id INT PRIMARY KEY, v TEXT, ok BOOLEAN)"); err != nil {
		t.Fatal(err)
	}
	id, initial := "9223372036854775807", "old"
	_, err = e.Records(RecordRequest{Table: "t", Operation: "insert", Fields: map[string]*string{"id": &id, "v": &initial}})
	if err != nil {
		t.Fatal(err)
	}
	get := func(e *Executor) Record {
		t.Helper()
		p, err := e.Records(RecordRequest{Table: "t", Operation: "list"})
		if err != nil || len(p.Rows) != 1 {
			t.Fatal(p, err)
		}
		return p.Rows[0]
	}
	original := get(e)
	for _, fields := range []map[string]*string{{"id": &id}, {"ok": &initial}, {"missing": nil}} {
		if _, err := e.Records(RecordRequest{Operation: "update", Table: "t", ID: original.ID, Version: original.Version, Fields: fields}); err == nil {
			t.Fatal("invalid update accepted")
		}
	}
	results := make(chan error, 2)
	for i := range 2 {
		go func() {
			value := fmt.Sprint(i)
			_, err := e.Records(RecordRequest{Table: "t", Operation: "update", ID: original.ID, Version: original.Version, Fields: map[string]*string{"v": &value}})
			results <- err
		}()
	}
	var winners, conflicts int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			winners++
		case errors.Is(err, ErrRecordChanged):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if winners != 1 || conflicts != 1 {
		t.Fatal(winners, conflicts)
	}
	if _, err := e.Records(RecordRequest{Table: "t", Operation: "delete", ID: original.ID, Version: original.Version}); !errors.Is(err, ErrRecordChanged) {
		t.Fatal(err)
	}
	winner := get(e)
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	recovered := get(New(reopened))
	if recovered.Version != winner.Version || *recovered.Fields["id"] != id || *recovered.Fields["v"] != *winner.Fields["v"] {
		t.Fatalf("recovery: %+v", recovered)
	}
}

func TestRecordFormPreservesIntegralFloatKey(t *testing.T) {
	e := New(storage.New())
	if _, err := e.Execute("CREATE TABLE nums (id FLOAT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"9007199254740992", "9007199254740993"} {
		_, err := e.Records(RecordRequest{Table: "nums", Operation: "insert", Fields: map[string]*string{"id": &key}})
		if err != nil {
			t.Fatal(err)
		}
		got, err := e.Execute("SELECT id FROM nums WHERE id = " + key)
		if err != nil || len(got.Rows) != 1 || fmt.Sprint(got.Rows[0][0]) != key {
			t.Fatal(got, err)
		}
	}
}

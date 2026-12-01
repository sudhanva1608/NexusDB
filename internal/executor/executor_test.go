package executor

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nexusdb/nexusdb/internal/storage"
)

type barrierStore struct {
	Store
	barriers int
	err      error
}

func (s *barrierStore) ReadBarrier() error {
	s.barriers++
	return s.err
}

func TestStatementsUseLinearizableBarrierOnce(t *testing.T) {
	store := &barrierStore{Store: storage.New()}
	engine := New(store)
	if _, err := engine.Execute("CREATE TABLE t (id INT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if store.barriers != 1 {
		t.Fatalf("write executed %d read barriers; want 1", store.barriers)
	}
	for _, query := range []string{"SHOW TABLES", "DESCRIBE t", "SELECT * FROM t"} {
		if _, err := engine.Execute(query); err != nil {
			t.Fatalf("Execute(%q): %v", query, err)
		}
	}
	if store.barriers != 4 {
		t.Fatalf("read queries used %d total barriers; want exactly 4", store.barriers)
	}
	store.err = errors.New("read quorum unavailable")
	if _, err := engine.Execute("SELECT * FROM t"); err == nil || err.Error() != "read quorum unavailable" {
		t.Fatalf("SELECT with failed barrier error = %v", err)
	}
}

func TestSQLLikeLifecycle(t *testing.T) {
	engine := New(storage.New())
	for _, sql := range []string{
		"CREATE TABLE students (id INT PRIMARY KEY, name TEXT, branch TEXT, active BOOLEAN)",
		"INSERT INTO students VALUES (101, 'Rahul', 'CSE', TRUE)",
		"INSERT INTO students VALUES (102, 'Maya', 'ISE', FALSE)",
	} {
		if _, err := engine.Execute(sql); err != nil {
			t.Fatalf("Execute(%q): %v", sql, err)
		}
	}
	result, err := engine.Execute("SELECT id, name FROM students WHERE id >= 101 ORDER BY id DESC LIMIT 1")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 || result.Rows[0][0] != json.Number("102") || result.Rows[0][1] != "Maya" {
		t.Fatalf("select result = %#v", result)
	}
	result, err = engine.Execute("UPDATE students SET branch = 'ISE' WHERE id = 101")
	if err != nil || result.RowsAffected != 1 {
		t.Fatalf("update = %#v, %v", result, err)
	}
	result, err = engine.Execute("SELECT COUNT(*) FROM students WHERE branch = 'ISE'")
	if err != nil || result.Rows[0][0] != 2 {
		t.Fatalf("count = %#v, %v", result, err)
	}
	result, err = engine.Execute("DELETE FROM students WHERE id = 102")
	if err != nil || result.RowsAffected != 1 {
		t.Fatalf("delete = %#v, %v", result, err)
	}
	result, err = engine.Execute("SHOW TABLES")
	if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != "students" {
		t.Fatalf("show tables = %#v, %v", result, err)
	}
	result, err = engine.Execute("DESCRIBE students")
	if err != nil || len(result.Rows) != 4 {
		t.Fatalf("describe = %#v, %v", result, err)
	}
	if _, err := engine.Execute("DROP TABLE students"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Execute("SELECT * FROM students"); err == nil {
		t.Fatal("SELECT after DROP succeeded")
	}
}

func TestExecutorValidatesSchemaAndPrimaryKey(t *testing.T) {
	engine := New(storage.New())
	if _, err := engine.Execute("CREATE TABLE t (id INT PRIMARY KEY, n TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Execute("INSERT INTO t VALUES (1, 'one')"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"INSERT INTO t VALUES (1, 'duplicate')",
		"INSERT INTO t VALUES ('wrong type', 'x')",
		"INSERT INTO t VALUES (1.5, 'fractional integer')",
		"SELECT missing FROM t",
		"SELECT * FROM t WHERE missing = 1",
		"UPDATE t SET id = 2 WHERE id = 1",
		"CREATE TABLE no_pk (id INT, value TEXT)",
	} {
		if _, err := engine.Execute(sql); err == nil {
			t.Errorf("Execute(%q) succeeded, want validation error", sql)
		}
	}
}

func TestMultiRowMutationReportsPartialAtomicityBoundary(t *testing.T) {
	engine := New(storage.New())
	if _, err := engine.Execute("CREATE TABLE t (id INT PRIMARY KEY, enabled BOOLEAN)"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"INSERT INTO t VALUES (1, TRUE)", "INSERT INTO t VALUES (2, TRUE)"} {
		if _, err := engine.Execute(sql); err != nil {
			t.Fatal(err)
		}
	}
	result, err := engine.Execute("DELETE FROM t WHERE enabled = TRUE")
	if err != nil || result.RowsAffected != 2 {
		t.Fatalf("multi-row DELETE = %#v, %v", result, err)
	}
}

func TestConcurrentInsertsPreservePrimaryKeyUniqueness(t *testing.T) {
	engine := New(storage.New())
	if _, err := engine.Execute("CREATE TABLE t (id INT PRIMARY KEY, value TEXT)"); err != nil {
		t.Fatal(err)
	}
	const writers = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := engine.Execute(fmt.Sprintf("INSERT INTO t VALUES (1, '%d')", i))
			if err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful inserts = %d; want exactly one", successes)
	}
}

func TestSchemaAndRowsPersistThroughWAL(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	engine := New(store)
	if _, err := engine.Execute("CREATE TABLE durable (id INT PRIMARY KEY, note TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Execute("INSERT INTO durable VALUES (7, 'survives reopen')"); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	store, err = storage.OpenPersistent(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	result, err := New(store).Execute("SELECT note FROM durable WHERE id = 7")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 || result.Rows[0][0] != "survives reopen" {
		t.Fatalf("reopened query = %#v", result)
	}
}

func TestIntegerComparisonsPreserveInt64Precision(t *testing.T) {
	engine := New(storage.New())
	if _, err := engine.Execute("CREATE TABLE large_ids (id INT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"INSERT INTO large_ids VALUES (9007199254740992)",
		"INSERT INTO large_ids VALUES (9007199254740993)",
	} {
		if _, err := engine.Execute(sql); err != nil {
			t.Fatal(err)
		}
	}
	result, err := engine.Execute("SELECT id FROM large_ids WHERE id = 9007199254740993")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Rows) != 1 {
		t.Fatalf("matched rows = %d, want 1", len(result.Rows))
	}
	got, ok := result.Rows[0][0].(json.Number)
	if !ok || got.String() != "9007199254740993" {
		t.Fatalf("integer result = %#v, want exact int64", result.Rows[0][0])
	}
}

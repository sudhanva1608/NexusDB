package executor

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/nexusdb/nexusdb/internal/storage"
)

type lookupStore struct {
	Store
	scans int
	failKey string
}

func (store *lookupStore) Keys(prefix string) []string {
	if strings.HasPrefix(prefix, rowPrefix) { store.scans++ }
	return store.Store.Keys(prefix)
}

func (store *lookupStore) Get(key string) ([]byte, bool, error) {
	if key == store.failKey { return nil, false, errors.New("injected row read failure") }
	return store.Store.Get(key)
}

func TestPrimaryLookupMatchesScanAndValidatesWholePredicate(t *testing.T) {
	store := &lookupStore{Store: storage.New()}
	engine := New(store)
	if _, err := engine.Execute("CREATE TABLE t (id INT PRIMARY KEY, value TEXT)"); err != nil { t.Fatal(err) }
	for id := int64(9007199254740992); id < 9007199254741022; id++ {
		if _, err := engine.Execute(fmt.Sprintf("INSERT INTO t VALUES (%d, 'value')", id)); err != nil { t.Fatal(err) }
	}
	for id := int64(9007199254740992); id < 9007199254741023; id++ {
		store.scans = 0
		query := fmt.Sprintf("SELECT * FROM t WHERE id=%d", id)
		indexed, err := engine.Execute(query)
		if err != nil || store.scans != 0 { t.Fatalf("lookup: %+v %v, scans=%d", indexed, err, store.scans) }
		scanned, err := engine.Execute(query + " OR id=-1")
		if err != nil || store.scans != 1 || !reflect.DeepEqual(indexed, scanned) { t.Fatalf("lookup disagrees with full scan: %+v %+v %v", indexed, scanned, err) }
	}
	for _, query := range []string{
		"SELECT * FROM t WHERE id=0 AND missing='x'",
		"UPDATE t SET value='x' WHERE id=0 AND missing='x'",
		"DELETE FROM t WHERE id=0 AND missing='x'",
	} {
		if _, err := engine.Execute(query); err == nil { t.Fatalf("skipped predicate validation: %s", query) }
	}
	store.failKey = rowKey("t", int64(9007199254740992))
	if _, err := engine.Execute("SELECT * FROM t WHERE id=9007199254740992"); err == nil || !strings.Contains(err.Error(), "injected") { t.Fatalf("read failure lost: %v", err) }
}

func TestIndexedMutationsPersistAndRespectResidualPredicates(t *testing.T) {
	directory := t.TempDir()
	persistent, err := storage.OpenPersistent(directory)
	if err != nil { t.Fatal(err) }
	defer func() { persistent.Close() }()
	store := &lookupStore{Store: persistent}
	engine := New(store)
	for _, query := range []string{
		"CREATE TABLE t (id INT PRIMARY KEY, value TEXT)",
		"INSERT INTO t VALUES (-9223372036854775808, 'old')",
		"INSERT INTO t VALUES (9223372036854775807, 'keep')",
		"UPDATE t SET value='new' WHERE (id=-9223372036854775808) AND value='old'",
		"DELETE FROM t WHERE id=9223372036854775807 AND value='different'",
	} { if _, err := engine.Execute(query); err != nil { t.Fatalf("%s: %v", query, err) } }
	if store.scans != 0 { t.Fatalf("indexed mutations scanned %d times", store.scans) }
	if err := persistent.Close(); err != nil { t.Fatal(err) }
	persistent, err = storage.OpenPersistent(directory)
	if err != nil { t.Fatal(err) }
	engine = New(persistent)
	result, err := engine.Execute("SELECT * FROM t WHERE id=-9223372036854775808")
	if err != nil || len(result.Rows) != 1 || result.Rows[0][0] != json.Number("-9223372036854775808") || result.Rows[0][1] != "new" { t.Fatalf("recovered lookup: %+v %v", result, err) }
	result, err = engine.Execute("DELETE FROM t WHERE id=-9223372036854775808")
	if err != nil || result.RowsAffected != 1 { t.Fatalf("delete: %+v %v", result, err) }
	result, err = engine.Execute("SELECT COUNT(*) FROM t")
	if err != nil || result.Rows[0][0] != 1 { t.Fatalf("residual predicate: %+v %v", result, err) }
}

func TestPrimaryKeyTypesAndFloatEquivalentSpellings(t *testing.T) {
	for _, check := range []struct { kind, first, equivalent string }{
		{"TEXT", "'key''value'", "'key''value'"},
		{"BOOLEAN", "TRUE", "TRUE"},
		{"FLOAT", "1000000", "1000000.0"},
		{"FLOAT", "-0.0", "0.0"},
	} {
		t.Run(check.kind+check.first, func(t *testing.T) {
			engine := New(storage.New())
			for _, query := range []string{"CREATE TABLE t (id " + check.kind + " PRIMARY KEY)", "INSERT INTO t VALUES (" + check.first + ")"} {
				if _, err := engine.Execute(query); err != nil { t.Fatal(err) }
			}
			if _, err := engine.Execute("INSERT INTO t VALUES (" + check.equivalent + ")"); err == nil { t.Fatal("equivalent primary key accepted") }
			result, err := engine.Execute("SELECT * FROM t WHERE id=" + check.equivalent)
			if err != nil || len(result.Rows) != 1 { t.Fatalf("lookup: %+v %v", result, err) }
		})
	}
}

package parser

import (
	"math"
	"strings"
	"testing"

	"github.com/nexusdb/nexusdb/internal/ast"
	"github.com/nexusdb/nexusdb/internal/lexer"
)

func TestIntegerBoundariesAndQueryLimits(t *testing.T) {
	statement, err := Parse("INSERT INTO t VALUES (-9223372036854775808, 9223372036854775807)")
	if err != nil { t.Fatal(err) }
	values := statement.(ast.Insert).Values
	if values[0].Value != int64(math.MinInt64) || values[1].Value != int64(math.MaxInt64) {
		t.Fatalf("integer bounds changed: %+v", values)
	}
	for _, query := range []string{
		"INSERT INTO t VALUES (9223372036854775808)",
		"INSERT INTO t VALUES (-9223372036854775809)",
		"SELECT * FROM t LIMIT 9223372036854775808",
		"SELECT * FROM t WHERE " + strings.Repeat("(", 65) + "id=1" + strings.Repeat(")", 65),
		"SELECT * FROM t WHERE " + strings.Repeat("id=1 OR ", 256) + "id=1",
		strings.Repeat(" ", lexer.MaxInputBytes+1),
		strings.Repeat("a ", lexer.MaxTokens+1),
	} {
		if _, err := Parse(query); err == nil { t.Fatalf("accepted query outside limits: %.100s", query) }
	}
	query := "SELECT * FROM t WHERE " + strings.Repeat("(", 64) + "id=1" + strings.Repeat(")", 64)
	if _, err := Parse(query); err != nil { t.Fatalf("supported nesting: %v", err) }
}

func FuzzParse(f *testing.F) {
	for _, query := range []string{
		"CREATE TABLE t (id INT PRIMARY KEY, value TEXT)",
		"INSERT INTO t VALUES (-9223372036854775808, 'quote''text')",
		"SELECT * FROM t WHERE id=1 AND (value='a' OR value=NULL)",
		"UPDATE t SET value='x' WHERE id=1",
		"DELETE FROM t WHERE id=1",
		"SELECT * FROM t LIMIT 9223372036854775808",
		"SELECT * FROM t WHERE (((",
	} { f.Add(query) }
	f.Fuzz(func(t *testing.T, query string) {
		if len(query) > lexer.MaxInputBytes { return }
		statement, err := Parse(query)
		if err == nil && statement == nil { t.Fatal("successful parse returned no statement") }
	})
}

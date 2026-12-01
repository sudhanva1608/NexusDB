package parser

import (
	"strings"
	"testing"

	"github.com/nexusdb/nexusdb/internal/ast"
)

func TestParseCreateTable(t *testing.T) {
	stmt, err := Parse("CREATE TABLE students (id INT, name TEXT, active BOOLEAN, PRIMARY KEY (id));")
	if err != nil {
		t.Fatal(err)
	}
	create, ok := stmt.(ast.CreateTable)
	if !ok {
		t.Fatalf("statement type = %T, want ast.CreateTable", stmt)
	}
	if create.Name != "students" || len(create.Columns) != 3 || !create.Columns[0].PrimaryKey {
		t.Fatalf("unexpected AST: %#v", create)
	}
}

func TestParseInsertAndNegativeValues(t *testing.T) {
	stmt, err := Parse("INSERT INTO metrics (id, delta, note) VALUES (1, -2.5, 'it''s fine')")
	if err != nil {
		t.Fatal(err)
	}
	insert := stmt.(ast.Insert)
	if len(insert.Columns) != 3 || insert.Values[1].Value != -2.5 || insert.Values[2].Value != "it's fine" {
		t.Fatalf("unexpected AST: %#v", insert)
	}
}

func TestParseSelectWherePrecedenceOrderAndLimit(t *testing.T) {
	stmt, err := Parse("SELECT id, name FROM students WHERE id >= 3 OR (name = 'A' AND id < 9) ORDER BY id DESC LIMIT 4")
	if err != nil {
		t.Fatal(err)
	}
	query := stmt.(ast.Select)
	if len(query.Columns) != 2 || query.OrderBy != "id" || !query.Descending || query.Limit == nil || *query.Limit != 4 {
		t.Fatalf("unexpected AST: %#v", query)
	}
	root, ok := query.Where.(ast.Logical)
	if !ok || root.Operator != "OR" {
		t.Fatalf("WHERE root = %#v; want OR", query.Where)
	}
	if _, ok := root.Right.(ast.Group); !ok {
		t.Fatalf("OR right expression = %T, want group", root.Right)
	}
}

func TestParseUpdateDeleteAndCount(t *testing.T) {
	update, err := Parse("UPDATE students SET branch = 'ISE', active = TRUE WHERE id = 101")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(update.(ast.Update).Assignments); got != 2 {
		t.Fatalf("assignment count = %d, want 2", got)
	}
	deleted, err := Parse("DELETE FROM students WHERE id = 101")
	if err != nil {
		t.Fatal(err)
	}
	if deleted.(ast.Delete).Table != "students" {
		t.Fatalf("unexpected delete: %#v", deleted)
	}
	count, err := Parse("SELECT COUNT(*) FROM students")
	if err != nil {
		t.Fatal(err)
	}
	if !count.(ast.Select).Count {
		t.Fatalf("COUNT(*) was not represented")
	}
}

func TestParseRejectsUnsupportedSyntaxAndReportsLocation(t *testing.T) {
	for _, input := range []string{"SELECT * FROM a JOIN b", "SELECT * FROM t; SELECT * FROM t", "SELECT * FROM t LIMIT -1"} {
		if _, err := Parse(input); err == nil {
			t.Errorf("Parse(%q) succeeded, want error", input)
		}
	}
	_, err := Parse("SELECT * FROM t\nWHERE id =")
	if err == nil || !strings.Contains(err.Error(), "line 2") || !strings.Contains(err.Error(), "column") {
		t.Fatalf("error = %v; want line and column", err)
	}
}

package planner

import (
	"testing"

	"github.com/nexusdb/nexusdb/internal/ast"
)

func TestBuildSelectScanPlan(t *testing.T) {
	limit := 5
	statement := ast.Select{Table: "students", Columns: []string{"id"}, Where: ast.Comparison{Left: "id", Operator: "=", Right: ast.Literal{Value: int64(7)}}, OrderBy: "id", Limit: &limit}
	plan, err := Build(statement)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Operation != Select || plan.Table != "students" || plan.Access != FullScan || len(plan.Projection) != 1 || plan.Limit == nil || *plan.Limit != 5 {
		t.Fatalf("plan = %#v", plan)
	}
}

func TestBindPrimaryKeyPreservesBooleanSemantics(t *testing.T) {
	primary := ast.ColumnDef{Name: "id", Type: ast.Int, PrimaryKey: true}
	comparison := ast.Comparison{Left: "ID", Operator: "=", Right: ast.Literal{Value: int64(7)}}
	other := ast.Comparison{Left: "value", Operator: "=", Right: ast.Literal{Value: "x"}}
	for _, check := range []struct { expression ast.Expr; path AccessPath }{
		{comparison, PrimaryKeyLookup},
		{ast.Group{Inner: comparison}, PrimaryKeyLookup},
		{ast.Logical{Operator: "AND", Left: other, Right: comparison}, PrimaryKeyLookup},
		{ast.Logical{Operator: "OR", Left: other, Right: comparison}, FullScan},
		{other, FullScan},
		{nil, FullScan},
	} {
		plan := BindPrimaryKey(Plan{Access: FullScan, Predicate: check.expression}, primary)
		if plan.Access != check.path { t.Fatalf("%+v: %s", check.expression, plan.Access) }
		if plan.Access == PrimaryKeyLookup && (plan.Key == nil || plan.Key.Value != int64(7)) { t.Fatalf("key: %+v", plan.Key) }
	}
	primary.Type = ast.Float
	if plan := BindPrimaryKey(Plan{Access: FullScan, Predicate: comparison}, primary); plan.Access != FullScan { t.Fatal("FLOAT requires numeric-equivalence scan") }
}

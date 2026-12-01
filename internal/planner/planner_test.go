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

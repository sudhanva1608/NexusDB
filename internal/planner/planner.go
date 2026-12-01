// Package planner converts parsed statements into a simple, inspectable
// execution plan. The current engine uses full table scans for predicates;
// primary-key access path selection is a later optimization.
package planner

import (
	"fmt"

	"github.com/nexusdb/nexusdb/internal/ast"
)

type Operation string

const (
	CreateTable   Operation = "create_table"
	DropTable     Operation = "drop_table"
	ShowTables    Operation = "show_tables"
	DescribeTable Operation = "describe_table"
	Insert        Operation = "insert"
	Select        Operation = "select"
	Update        Operation = "update"
	Delete        Operation = "delete"
)

type AccessPath string

const (
	NoScan   AccessPath = "none"
	FullScan AccessPath = "full_scan"
)

type Plan struct {
	Operation  Operation
	Table      string
	Access     AccessPath
	Predicate  ast.Expr
	Projection []string
	OrderBy    string
	Limit      *int
}

func Build(statement ast.Statement) (Plan, error) {
	switch query := statement.(type) {
	case ast.CreateTable:
		return Plan{Operation: CreateTable, Table: query.Name, Access: NoScan}, nil
	case ast.DropTable:
		return Plan{Operation: DropTable, Table: query.Name, Access: NoScan}, nil
	case ast.ShowTables:
		return Plan{Operation: ShowTables, Access: NoScan}, nil
	case ast.DescribeTable:
		return Plan{Operation: DescribeTable, Table: query.Name, Access: NoScan}, nil
	case ast.Insert:
		return Plan{Operation: Insert, Table: query.Table, Access: NoScan}, nil
	case ast.Select:
		projection := append([]string(nil), query.Columns...)
		if query.Count {
			projection = []string{"COUNT(*)"}
		}
		return Plan{Operation: Select, Table: query.Table, Access: FullScan, Predicate: query.Where, Projection: projection, OrderBy: query.OrderBy, Limit: query.Limit}, nil
	case ast.Update:
		return Plan{Operation: Update, Table: query.Table, Access: FullScan, Predicate: query.Where}, nil
	case ast.Delete:
		return Plan{Operation: Delete, Table: query.Table, Access: FullScan, Predicate: query.Where}, nil
	default:
		return Plan{}, fmt.Errorf("planner: unsupported statement type %T", statement)
	}
}

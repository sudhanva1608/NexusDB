// Package ast defines the syntax tree shared by the parser and query engine.
package ast

type Statement interface{ statementNode() }

type DataType string

const (
	Int     DataType = "INT"
	Float   DataType = "FLOAT"
	Text    DataType = "TEXT"
	Boolean DataType = "BOOLEAN"
)

type ColumnDef struct {
	Name       string
	Type       DataType
	PrimaryKey bool
}

type CreateTable struct {
	Name    string
	Columns []ColumnDef
}

func (CreateTable) statementNode() {}

type DropTable struct{ Name string }

func (DropTable) statementNode() {}

type ShowTables struct{}

func (ShowTables) statementNode() {}

type DescribeTable struct{ Name string }

func (DescribeTable) statementNode() {}

type Literal struct {
	Value  any
	IsNull bool
}

type Insert struct {
	Table   string
	Columns []string
	Values  []Literal
}

func (Insert) statementNode() {}

type Select struct {
	Table      string
	Columns    []string
	Count      bool
	Where      Expr
	OrderBy    string
	Descending bool
	Limit      *int
}

func (Select) statementNode() {}

type Assignment struct {
	Column string
	Value  Literal
}

type Update struct {
	Table       string
	Assignments []Assignment
	Where       Expr
}

func (Update) statementNode() {}

type Delete struct {
	Table string
	Where Expr
}

func (Delete) statementNode() {}

type Expr interface{ exprNode() }

type Comparison struct {
	Left     string
	Operator string
	Right    Literal
}

func (Comparison) exprNode() {}

type Logical struct {
	Operator string
	Left     Expr
	Right    Expr
}

func (Logical) exprNode() {}

type Group struct{ Inner Expr }

func (Group) exprNode() {}

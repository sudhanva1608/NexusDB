// Package executor validates and runs parsed query AST nodes over a key-value
// store. Optional store capabilities provide Raft read barriers and replicated
// mutations without coupling the query engine to the consensus package.
package executor

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/nexusdb/nexusdb/internal/ast"
	"github.com/nexusdb/nexusdb/internal/parser"
	"github.com/nexusdb/nexusdb/internal/planner"
	"github.com/nexusdb/nexusdb/internal/storage"
)

const schemaPrefix = "__nexus/schema/"
const rowPrefix = "__nexus/row/"

type Store = storage.KeyValue

type Result struct {
	Consensus    *storage.AppliedState `json:"consensus,omitempty"`
	Columns      []string              `json:"columns"`
	Rows         [][]any               `json:"rows"`
	RowsAffected int                   `json:"rows_affected"`
}

type schema struct {
	Name       string          `json:"name"`
	Columns    []ast.ColumnDef `json:"columns"`
	PrimaryKey string          `json:"primary_key"`
}

type Executor struct {
	store Store
	mu    sync.Mutex
}

func New(store Store) *Executor { return &Executor{store: store} }

func (e *Executor) Execute(sql string) (Result, error) {
	statement, err := parser.Parse(sql)
	if err != nil {
		return Result{}, err
	}
	return e.ExecuteStatement(statement)
}

func (e *Executor) ExecuteStatement(statement ast.Statement) (Result, error) {
	return withStatement(e, func(view *Executor) (Result, error) {
		result, err := view.execute(statement)
		if state, ok := view.store.(interface{ AppliedState() *storage.AppliedState }); ok && err == nil {
			result.Consensus = state.AppliedState()
		}
		return result, err
	})
}

func withStatement[T any](e *Executor, run func(*Executor) (T, error)) (T, error) {
	var zero T
	e.mu.Lock()
	defer e.mu.Unlock()
	if scoped, ok := e.store.(interface {
		BeginStatement() (Store, func() error, error)
	}); ok {
		store, finish, err := scoped.BeginStatement()
		if err != nil {
			return zero, err
		}
		result, err := run(New(store))
		if termErr := finish(); termErr != nil && err == nil {
			return zero, termErr
		}
		return result, err
	}
	// The executor also reads local state while validating or applying writes
	// (for example, duplicate-key checks and UPDATE scans). Establish the same
	// committed prefix before every SQL statement in a replicated deployment.
	if barrier, ok := e.store.(interface{ ReadBarrier() error }); ok {
		if err := barrier.ReadBarrier(); err != nil {
			return zero, err
		}
	}
	return run(e)
}

func (e *Executor) execute(statement ast.Statement) (Result, error) {
	plan, err := planner.Build(statement)
	if err != nil {
		return Result{}, err
	}
	switch plan.Operation {
	case planner.CreateTable:
		query := statement.(ast.CreateTable)
		return e.createTable(query)
	case planner.DropTable:
		query := statement.(ast.DropTable)
		return e.dropTable(query)
	case planner.ShowTables:
		return e.showTables()
	case planner.DescribeTable:
		query := statement.(ast.DescribeTable)
		return e.describeTable(query)
	case planner.Insert:
		query := statement.(ast.Insert)
		return e.insert(query)
	case planner.Select:
		query := statement.(ast.Select)
		return e.selectRows(query)
	case planner.Update:
		query := statement.(ast.Update)
		return e.update(query)
	case planner.Delete:
		query := statement.(ast.Delete)
		return e.delete(query)
	default:
		return Result{}, fmt.Errorf("executor: unsupported operation %q", plan.Operation)
	}
}

func (e *Executor) createTable(query ast.CreateTable) (Result, error) {
	name := normalize(query.Name)
	if name == "" {
		return Result{}, errors.New("schema: table name must not be empty")
	}
	key := schemaKey(name)
	if _, exists, err := e.store.Get(key); err != nil {
		return Result{}, err
	} else if exists {
		return Result{}, fmt.Errorf("schema: table %q already exists", name)
	}
	columns := make([]ast.ColumnDef, len(query.Columns))
	copy(columns, query.Columns)
	seen := make(map[string]bool, len(columns))
	primary := ""
	for i := range columns {
		columns[i].Name = normalize(columns[i].Name)
		if columns[i].Name == "" || seen[columns[i].Name] {
			return Result{}, fmt.Errorf("schema: duplicate or empty column %q", columns[i].Name)
		}
		seen[columns[i].Name] = true
		if columns[i].Type != ast.Int && columns[i].Type != ast.Float && columns[i].Type != ast.Text && columns[i].Type != ast.Boolean {
			return Result{}, fmt.Errorf("schema: unsupported type %q", columns[i].Type)
		}
		if columns[i].PrimaryKey {
			if primary != "" {
				return Result{}, errors.New("schema: only one primary key is supported")
			}
			primary = columns[i].Name
		}
	}
	if primary == "" {
		return Result{}, errors.New("schema: table requires one primary key")
	}
	encoded, err := json.Marshal(schema{Name: name, Columns: columns, PrimaryKey: primary})
	if err != nil {
		return Result{}, fmt.Errorf("schema: encode: %w", err)
	}
	if err := e.store.Set(key, encoded); err != nil {
		return Result{}, err
	}
	return Result{RowsAffected: 1}, nil
}

func (e *Executor) dropTable(query ast.DropTable) (Result, error) {
	table, err := e.loadSchema(query.Name)
	if err != nil {
		return Result{}, err
	}
	rows := e.store.Keys(rowsPrefix(table.Name))
	deleted := 0
	for _, key := range rows {
		ok, err := e.store.Delete(key)
		if err != nil {
			return Result{RowsAffected: deleted}, fmt.Errorf("drop table %q partially applied: %w", table.Name, err)
		}
		if ok {
			deleted++
		}
	}
	ok, err := e.store.Delete(schemaKey(table.Name))
	if err != nil {
		return Result{RowsAffected: deleted}, fmt.Errorf("drop table %q partially applied: %w", table.Name, err)
	}
	if ok {
		deleted++
	}
	return Result{RowsAffected: deleted}, nil
}

func (e *Executor) showTables() (Result, error) {
	keys := e.store.Keys(schemaPrefix)
	result := Result{Columns: []string{"table_name"}, Rows: make([][]any, 0, len(keys))}
	for _, key := range keys {
		data, exists, err := e.store.Get(key)
		if err != nil {
			return Result{}, err
		}
		if !exists {
			continue
		}
		var table schema
		if err := json.Unmarshal(data, &table); err != nil {
			return Result{}, fmt.Errorf("schema: decode %q: %w", key, err)
		}
		result.Rows = append(result.Rows, []any{table.Name})
	}
	return result, nil
}

func (e *Executor) describeTable(query ast.DescribeTable) (Result, error) {
	table, err := e.loadSchema(query.Name)
	if err != nil {
		return Result{}, err
	}
	result := Result{Columns: []string{"column_name", "data_type", "primary_key"}, Rows: make([][]any, 0, len(table.Columns))}
	for _, column := range table.Columns {
		result.Rows = append(result.Rows, []any{column.Name, string(column.Type), column.PrimaryKey})
	}
	return result, nil
}

func (e *Executor) insert(query ast.Insert) (Result, error) {
	table, err := e.loadSchema(query.Table)
	if err != nil {
		return Result{}, err
	}
	values := make(map[string]any, len(table.Columns))
	for _, column := range table.Columns {
		values[column.Name] = nil
	}
	columns := query.Columns
	if len(columns) == 0 {
		columns = make([]string, len(table.Columns))
		for i, column := range table.Columns {
			columns[i] = column.Name
		}
	}
	if len(columns) != len(query.Values) {
		return Result{}, fmt.Errorf("query: INSERT column/value count mismatch")
	}
	seen := make(map[string]bool, len(columns))
	for i, name := range columns {
		name = normalize(name)
		column, exists := table.column(name)
		if !exists {
			return Result{}, fmt.Errorf("schema: unknown column %q", name)
		}
		if seen[name] {
			return Result{}, fmt.Errorf("query: duplicate INSERT column %q", name)
		}
		seen[name] = true
		value := literalValue(query.Values[i])
		if err := validateValue(column, value); err != nil {
			return Result{}, err
		}
		values[name] = value
	}
	primary := values[table.PrimaryKey]
	if primary == nil {
		return Result{}, fmt.Errorf("schema: primary key %q cannot be NULL", table.PrimaryKey)
	}
	key := rowKey(table.Name, primary)
	if _, exists, err := e.store.Get(key); err != nil {
		return Result{}, err
	} else if exists {
		return Result{}, fmt.Errorf("constraint: duplicate primary key %v", primary)
	}
	primaryColumn, _ := table.column(table.PrimaryKey)
	if primaryColumn.Type == ast.Float {
		rows, err := e.candidateRows(table, nil)
		if err != nil { return Result{}, err }
		for _, row := range rows {
			if comparison, ok := compareValues(row.values[table.PrimaryKey], primary); ok && comparison == 0 {
				return Result{}, fmt.Errorf("constraint: duplicate primary key %v", primary)
			}
		}
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return Result{}, fmt.Errorf("query: encode row: %w", err)
	}
	if err := e.store.Set(key, encoded); err != nil {
		return Result{}, err
	}
	return Result{RowsAffected: 1}, nil
}

type storedRow struct {
	key    string
	values map[string]any
}

func (e *Executor) selectRows(query ast.Select) (Result, error) {
	table, err := e.loadSchema(query.Table)
	if err != nil {
		return Result{}, err
	}
	columns := query.Columns
	if query.Count {
		columns = []string{"count"}
	} else if len(columns) == 1 && columns[0] == "*" {
		columns = make([]string, len(table.Columns))
		for i, column := range table.Columns {
			columns[i] = column.Name
		}
	} else {
		for i := range columns {
			columns[i] = normalize(columns[i])
			if _, ok := table.column(columns[i]); !ok {
				return Result{}, fmt.Errorf("schema: unknown column %q", columns[i])
			}
		}
	}
	if query.OrderBy != "" {
		query.OrderBy = normalize(query.OrderBy)
		if _, ok := table.column(query.OrderBy); !ok {
			return Result{}, fmt.Errorf("schema: unknown ORDER BY column %q", query.OrderBy)
		}
	}
	if err := validateWhere(table, query.Where); err != nil {
		return Result{}, err
	}
	rows, err := e.candidateRows(table, query.Where)
	if err != nil {
		return Result{}, err
	}
	filtered := rows[:0]
	for _, row := range rows {
		matches, err := matchesWhere(query.Where, row.values)
		if err != nil {
			return Result{}, err
		}
		if matches {
			filtered = append(filtered, row)
		}
	}
	if query.OrderBy != "" {
		sort.SliceStable(filtered, func(i, j int) bool {
			cmp := compare(filtered[i].values[query.OrderBy], filtered[j].values[query.OrderBy])
			if query.Descending {
				return cmp > 0
			}
			return cmp < 0
		})
	}
	if query.Limit != nil && *query.Limit < len(filtered) {
		filtered = filtered[:*query.Limit]
	}
	if query.Count {
		return Result{Columns: []string{"count"}, Rows: [][]any{{len(filtered)}}}, nil
	}
	result := Result{Columns: columns, Rows: make([][]any, 0, len(filtered))}
	for _, row := range filtered {
		values := make([]any, len(columns))
		for i, col := range columns {
			values[i] = row.values[col]
		}
		result.Rows = append(result.Rows, values)
	}
	return result, nil
}

func (e *Executor) update(query ast.Update) (Result, error) {
	table, err := e.loadSchema(query.Table)
	if err != nil {
		return Result{}, err
	}
	assigned := make(map[string]bool, len(query.Assignments))
	for i := range query.Assignments {
		query.Assignments[i].Column = normalize(query.Assignments[i].Column)
		if assigned[query.Assignments[i].Column] {
			return Result{}, fmt.Errorf("query: duplicate SET column %q", query.Assignments[i].Column)
		}
		assigned[query.Assignments[i].Column] = true
		column, ok := table.column(query.Assignments[i].Column)
		if !ok {
			return Result{}, fmt.Errorf("schema: unknown column %q", query.Assignments[i].Column)
		}
		if column.PrimaryKey {
			return Result{}, errors.New("query: updating a primary key is not supported")
		}
		if err := validateValue(column, literalValue(query.Assignments[i].Value)); err != nil {
			return Result{}, err
		}
	}
	if err := validateWhere(table, query.Where); err != nil {
		return Result{}, err
	}
	rows, err := e.candidateRows(table, query.Where)
	if err != nil {
		return Result{}, err
	}
	affected := 0
	for _, row := range rows {
		matches, err := matchesWhere(query.Where, row.values)
		if err != nil {
			return Result{RowsAffected: affected}, err
		}
		if !matches {
			continue
		}
		for _, assignment := range query.Assignments {
			row.values[assignment.Column] = literalValue(assignment.Value)
		}
		encoded, err := json.Marshal(row.values)
		if err != nil {
			return Result{RowsAffected: affected}, err
		}
		if err := e.store.Set(row.key, encoded); err != nil {
			return Result{RowsAffected: affected}, fmt.Errorf("UPDATE partially applied: %w", err)
		}
		affected++
	}
	return Result{RowsAffected: affected}, nil
}

func (e *Executor) delete(query ast.Delete) (Result, error) {
	table, err := e.loadSchema(query.Table)
	if err != nil {
		return Result{}, err
	}
	if err := validateWhere(table, query.Where); err != nil {
		return Result{}, err
	}
	rows, err := e.candidateRows(table, query.Where)
	if err != nil {
		return Result{}, err
	}
	affected := 0
	for _, row := range rows {
		matches, err := matchesWhere(query.Where, row.values)
		if err != nil {
			return Result{RowsAffected: affected}, err
		}
		if !matches {
			continue
		}
		if _, err := e.store.Delete(row.key); err != nil {
			return Result{RowsAffected: affected}, fmt.Errorf("DELETE partially applied: %w", err)
		}
		affected++
	}
	return Result{RowsAffected: affected}, nil
}

func (e *Executor) candidateRows(table schema, predicate ast.Expr) ([]storedRow, error) {
	primary, _ := table.column(table.PrimaryKey)
	plan := planner.BindPrimaryKey(planner.Plan{Access: planner.FullScan, Predicate: predicate}, primary)
	var keys []string
	if plan.Access == planner.PrimaryKeyLookup {
		if plan.Key.IsNull { return nil, nil }
		keys = []string{rowKey(table.Name, literalValue(*plan.Key))}
	} else {
		keys = e.store.Keys(rowsPrefix(table.Name))
	}
	rows := make([]storedRow, 0, len(keys))
	for _, key := range keys {
		data, exists, err := e.store.Get(key)
		if err != nil {
			return nil, err
		}
		if !exists {
			continue
		}
		values, err := decodeRow(key, data)
		if err != nil {
			return nil, err
		}
		rows = append(rows, storedRow{key: key, values: values})
	}
	return rows, nil
}

func decodeRow(key string, data []byte) (map[string]any, error) {
	var values map[string]any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&values); err != nil {
		return nil, fmt.Errorf("query: decode row %q: %w", key, err)
	}
	return values, nil
}

func (e *Executor) loadSchema(name string) (schema, error) {
	name = normalize(name)
	data, exists, err := e.store.Get(schemaKey(name))
	if err != nil {
		return schema{}, err
	}
	if !exists {
		return schema{}, fmt.Errorf("schema: table %q does not exist", name)
	}
	var table schema
	if err := json.Unmarshal(data, &table); err != nil {
		return schema{}, fmt.Errorf("schema: decode table %q: %w", name, err)
	}
	return table, nil
}

func (s schema) column(name string) (ast.ColumnDef, bool) {
	for _, col := range s.Columns {
		if col.Name == name {
			return col, true
		}
	}
	return ast.ColumnDef{}, false
}
func normalize(s string) string     { return strings.ToLower(strings.TrimSpace(s)) }
func schemaKey(name string) string  { return schemaPrefix + name }
func rowsPrefix(name string) string { return rowPrefix + name + "/" }
func rowKey(table string, primary any) string {
	encoded := base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprint(primary)))
	return rowsPrefix(table) + encoded
}
func literalValue(value ast.Literal) any {
	if value.IsNull {
		return nil
	}
	return value.Value
}

func validateWhere(table schema, expr ast.Expr) error {
	switch node := expr.(type) {
	case nil:
		return nil
	case ast.Group:
		return validateWhere(table, node.Inner)
	case ast.Logical:
		if err := validateWhere(table, node.Left); err != nil {
			return err
		}
		return validateWhere(table, node.Right)
	case ast.Comparison:
		column, ok := table.column(normalize(node.Left))
		if !ok {
			return fmt.Errorf("schema: unknown WHERE column %q", node.Left)
		}
		if !node.Right.IsNull {
			if err := validateValue(column, node.Right.Value); err != nil {
				return err
			}
		}
		if node.Right.IsNull && node.Operator != "=" && node.Operator != "!=" && node.Operator != "<>" {
			return errors.New("query: NULL supports only equality comparisons")
		}
		return nil
	default:
		return fmt.Errorf("query: unsupported expression %T", expr)
	}
}

func validateValue(column ast.ColumnDef, value any) error {
	if value == nil {
		if column.PrimaryKey {
			return fmt.Errorf("schema: primary key %q cannot be NULL", column.Name)
		}
		return nil
	}
	valid := false
	switch column.Type {
	case ast.Int:
		_, valid = value.(int64)
	case ast.Float:
		switch value.(type) {
		case int64, float64:
			valid = true
		}
	case ast.Text:
		_, valid = value.(string)
	case ast.Boolean:
		_, valid = value.(bool)
	}
	if !valid {
		return fmt.Errorf("schema: value for %q must have type %s", column.Name, column.Type)
	}
	return nil
}

func matchesWhere(expr ast.Expr, row map[string]any) (bool, error) {
	if expr == nil {
		return true, nil
	}
	switch node := expr.(type) {
	case ast.Group:
		return matchesWhere(node.Inner, row)
	case ast.Logical:
		left, err := matchesWhere(node.Left, row)
		if err != nil {
			return false, err
		}
		if node.Operator == "AND" && !left {
			return false, nil
		}
		if node.Operator == "OR" && left {
			return true, nil
		}
		right, err := matchesWhere(node.Right, row)
		if err != nil {
			return false, err
		}
		if node.Operator == "AND" {
			return left && right, nil
		}
		return left || right, nil
	case ast.Comparison:
		left, exists := row[normalize(node.Left)]
		if !exists {
			return false, fmt.Errorf("schema: unknown WHERE column %q", node.Left)
		}
		right := literalValue(node.Right)
		if left == nil || right == nil {
			if node.Operator == "=" {
				return left == nil && right == nil, nil
			}
			if node.Operator == "!=" || node.Operator == "<>" {
				return (left == nil) != (right == nil), nil
			}
			return false, nil
		}
		cmp, ok := compareValues(left, right)
		if !ok {
			return false, fmt.Errorf("query: cannot compare %T with %T", left, right)
		}
		switch node.Operator {
		case "=":
			return cmp == 0, nil
		case "!=", "<>":
			return cmp != 0, nil
		case "<":
			return cmp < 0, nil
		case "<=":
			return cmp <= 0, nil
		case ">":
			return cmp > 0, nil
		case ">=":
			return cmp >= 0, nil
		}
	}
	return false, fmt.Errorf("query: unsupported expression %T", expr)
}

func compare(a, b any) int { value, _ := compareValues(a, b); return value }

func compareValues(a, b any) (int, bool) {
	if ai, ok := integer(a); ok {
		if bi, ok := integer(b); ok {
			if ai < bi {
				return -1, true
			}
			if ai > bi {
				return 1, true
			}
			return 0, true
		}
	}
	if an, ok := number(a); ok {
		if bn, ok := number(b); ok {
			if an < bn {
				return -1, true
			}
			if an > bn {
				return 1, true
			}
			return 0, true
		}
	}
	if av, ok := a.(string); ok {
		bv, ok := b.(string)
		if !ok {
			return 0, false
		}
		if av < bv {
			return -1, true
		}
		if av > bv {
			return 1, true
		}
		return 0, true
	}
	if av, ok := a.(bool); ok {
		bv, ok := b.(bool)
		if !ok {
			return 0, false
		}
		if av == bv {
			return 0, true
		}
		if !av {
			return -1, true
		}
		return 1, true
	}
	return 0, false
}

func number(value any) (float64, bool) {
	switch n := value.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	default:
		return 0, false
	}
}

func integer(value any) (int64, bool) {
	switch n := value.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

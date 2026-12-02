package executor

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/nexusdb/nexusdb/internal/ast"
)

var ErrRecordChanged = errors.New("record changed or was deleted; reload it before editing")

type RecordRequest struct {
	Operation string             `json:"operation"`
	Table     string             `json:"table"`
	ID        string             `json:"id,omitempty"`
	Version   string             `json:"version,omitempty"`
	Fields    map[string]*string `json:"fields,omitempty"`
	After     string             `json:"after,omitempty"`
	Limit     int                `json:"limit,omitempty"`
	Search    string             `json:"search,omitempty"`
}

type Record struct {
	ID      string             `json:"id"`
	Version string             `json:"version"`
	Fields  map[string]*string `json:"fields"`
}

type RecordPage struct {
	Columns      []ast.ColumnDef `json:"columns,omitempty"`
	Rows         []Record        `json:"rows"`
	Next         string          `json:"next,omitempty"`
	RowsAffected int             `json:"rows_affected"`
}

func (e *Executor) Records(req RecordRequest) (RecordPage, error) {
	if req.Operation != "list" && (req.Limit != 0 || req.Search != "" || req.After != "") {
		return RecordPage{}, errors.New("cursor, limit and search apply only to list requests")
	}
	if (req.Operation == "list" || req.Operation == "insert") && (req.ID != "" || req.Version != "") {
		return RecordPage{}, errors.New("record identity and version apply only to updates and deletes")
	}
	if (req.Operation == "delete" || req.Operation == "list") && req.Fields != nil {
		return RecordPage{}, errors.New("fields apply only to inserts and updates")
	}
	return withStatement(e, func(view *Executor) (RecordPage, error) {
		table, err := view.loadSchema(req.Table)
		if err != nil {
			return RecordPage{}, err
		}
		switch req.Operation {
		case "list":
			return view.recordPage(table, req)
		case "insert", "update", "delete":
			return view.changeRecord(table, req)
		default:
			return RecordPage{}, errors.New("unknown record operation")
		}
	})
}

// The leading dot distinguishes the empty TEXT primary key from an absent cursor.
func recordSuffix(token string) (string, error) {
	suffix, ok := strings.CutPrefix(token, ".")
	if !ok {
		return "", errors.New("invalid record identifier")
	}
	if _, err := base64.RawURLEncoding.Strict().DecodeString(suffix); err != nil {
		return "", errors.New("invalid record identifier")
	}
	return suffix, nil
}

func recordVersion(data []byte) string {
	sum := sha256.Sum256(data)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (e *Executor) recordPage(table schema, req RecordRequest) (RecordPage, error) {
	limit := req.Limit
	if limit == 0 {
		limit = 25
	}
	if limit < 1 || limit > 100 {
		return RecordPage{}, errors.New("page size must be between 1 and 100")
	}
	prefix := rowsPrefix(table.Name)
	keys := e.store.Keys(prefix)
	if req.After != "" {
		suffix, err := recordSuffix(req.After)
		if err != nil {
			return RecordPage{}, err
		}
		after := prefix + suffix
		keys = keys[sort.Search(len(keys), func(i int) bool { return keys[i] > after }):]
	}
	page := RecordPage{Columns: table.Columns, Rows: []Record{}}
	search := strings.ToLower(req.Search)
	for _, key := range keys {
		data, found, err := e.store.Get(key)
		if err != nil {
			return RecordPage{}, err
		}
		if !found {
			continue
		}
		values, err := decodeRow(key, data)
		if err != nil {
			return RecordPage{}, err
		}
		row := Record{ID: "." + strings.TrimPrefix(key, prefix), Fields: make(map[string]*string, len(table.Columns))}
		match := search == ""
		for _, column := range table.Columns {
			value := values[column.Name]
			display := "NULL"
			if value != nil {
				display = fmt.Sprint(value)
				row.Fields[column.Name] = &display
			} else {
				row.Fields[column.Name] = nil
			}
			if !match {
				match = strings.Contains(strings.ToLower(display), search)
			}
		}
		if !match {
			continue
		}
		if len(page.Rows) == limit {
			page.Next = page.Rows[limit-1].ID
			break
		}
		row.Version = recordVersion(data)
		page.Rows = append(page.Rows, row)
	}
	return page, nil
}

func formLiteral(column ast.ColumnDef, text *string) (ast.Literal, error) {
	if text == nil {
		return ast.Literal{IsNull: true}, validateValue(column, nil)
	}
	var value any
	var err error
	switch column.Type {
	case ast.Int:
		value, err = strconv.ParseInt(*text, 10, 64)
	case ast.Float:
		// SQL also accepts an integer literal in a FLOAT column. Preserve
		// that representation, including primary keys beyond 2^53.
		if integer, intErr := strconv.ParseInt(*text, 10, 64); intErr == nil {
			value = integer
			break
		}
		var number float64
		number, err = strconv.ParseFloat(*text, 64)
		if math.IsNaN(number) || math.IsInf(number, 0) {
			err = errors.New("expected a finite number")
		}
		value = number
	case ast.Boolean:
		if *text != "true" && *text != "false" {
			err = errors.New("expected true or false")
		}
		value = *text == "true"
	case ast.Text:
		value = *text
	}
	if err != nil {
		return ast.Literal{}, fmt.Errorf("%s requires %s: %w", column.Name, column.Type, err)
	}
	return ast.Literal{Value: value}, validateValue(column, value)
}

func (e *Executor) changeRecord(table schema, req RecordRequest) (RecordPage, error) {
	var key string
	var values map[string]any
	if req.Operation != "insert" {
		suffix, err := recordSuffix(req.ID)
		if err != nil {
			return RecordPage{}, err
		}
		key = rowsPrefix(table.Name) + suffix
		data, found, err := e.store.Get(key)
		if err != nil {
			return RecordPage{}, err
		}
		if !found || recordVersion(data) != req.Version {
			return RecordPage{}, ErrRecordChanged
		}
		if req.Operation == "delete" {
			if _, err := e.store.Delete(key); err != nil {
				return RecordPage{}, err
			}
			return RecordPage{RowsAffected: 1}, nil
		}
		values, err = decodeRow(key, data)
		if err != nil {
			return RecordPage{}, err
		}
	}
	if len(req.Fields) == 0 {
		return RecordPage{}, errors.New("at least one field is required")
	}
	insert := ast.Insert{Table: table.Name}
	for name, text := range req.Fields {
		column, ok := table.column(name)
		if !ok {
			return RecordPage{}, fmt.Errorf("unknown column %q", name)
		}
		literal, err := formLiteral(column, text)
		if err != nil {
			return RecordPage{}, err
		}
		if req.Operation == "insert" {
			insert.Columns = append(insert.Columns, name)
			insert.Values = append(insert.Values, literal)
		} else {
			if column.PrimaryKey {
				return RecordPage{}, errors.New("the primary key cannot be edited")
			}
			values[name] = literalValue(literal)
		}
	}
	if req.Operation == "insert" {
		result, err := e.insert(insert)
		return RecordPage{RowsAffected: result.RowsAffected}, err
	}
	encoded, err := json.Marshal(values)
	if err != nil {
		return RecordPage{}, err
	}
	if err := e.store.Set(key, encoded); err != nil {
		return RecordPage{}, err
	}
	return RecordPage{RowsAffected: 1}, nil
}

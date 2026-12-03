// Package parser turns the lexer stream into validated query AST nodes.
package parser

import (
	"fmt"
	"strconv"

	"github.com/nexusdb/nexusdb/internal/ast"
	"github.com/nexusdb/nexusdb/internal/lexer"
)

type Error struct {
	Line   int
	Column int
	Msg    string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d, column %d: %s", e.Line, e.Column, e.Msg) }

type Parser struct {
	tokens []lexer.Token
	pos    int
	depth int
	terms int
}

func Parse(input string) (ast.Statement, error) {
	tokens, err := lexer.Lex(input)
	if err != nil {
		return nil, err
	}
	return ParseTokens(tokens)
}

func ParseTokens(tokens []lexer.Token) (ast.Statement, error) {
	if len(tokens) > lexer.MaxTokens {
		return nil, fmt.Errorf("parser: query exceeds token limit")
	}
	if len(tokens) == 0 || tokens[len(tokens)-1].Type != lexer.EOF {
		return nil, fmt.Errorf("parser: token stream must end with EOF")
	}
	p := &Parser{tokens: tokens}
	statement, err := p.statement()
	if err != nil {
		return nil, err
	}
	if p.match(lexer.Semicolon) { /* optional terminator */
	}
	if !p.check(lexer.EOF) {
		return nil, p.errorf("unexpected token %q after statement", p.current().Value)
	}
	return statement, nil
}

func (p *Parser) statement() (ast.Statement, error) {
	switch p.current().Type {
	case lexer.Create:
		return p.createTable()
	case lexer.Drop:
		return p.dropTable()
	case lexer.Show:
		p.advance()
		if _, err := p.expect(lexer.Tables); err != nil {
			return nil, err
		}
		return ast.ShowTables{}, nil
	case lexer.Describe:
		p.advance()
		name, err := p.identifier()
		if err != nil {
			return nil, err
		}
		return ast.DescribeTable{Name: name}, nil
	case lexer.Insert:
		return p.insert()
	case lexer.Select:
		return p.selectQuery()
	case lexer.Update:
		return p.update()
	case lexer.Delete:
		return p.delete()
	default:
		return nil, p.errorf("expected a supported statement, got %q", p.current().Value)
	}
}

func (p *Parser) createTable() (ast.Statement, error) {
	p.advance()
	if _, err := p.expect(lexer.Table); err != nil {
		return nil, err
	}
	name, err := p.identifier()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.LeftParen); err != nil {
		return nil, err
	}
	var columns []ast.ColumnDef
	primaryKey := ""
	for {
		if p.match(lexer.Primary) {
			if primaryKey != "" {
				return nil, p.errorf("table may define only one primary key")
			}
			if _, err := p.expect(lexer.Key); err != nil {
				return nil, err
			}
			if _, err := p.expect(lexer.LeftParen); err != nil {
				return nil, err
			}
			primaryKey, err = p.identifier()
			if err != nil {
				return nil, err
			}
			if _, err := p.expect(lexer.RightParen); err != nil {
				return nil, err
			}
		} else {
			column, err := p.columnDefinition()
			if err != nil {
				return nil, err
			}
			if column.PrimaryKey {
				if primaryKey != "" {
					return nil, p.errorf("table may define only one primary key")
				}
				primaryKey = column.Name
			}
			columns = append(columns, column)
		}
		if !p.match(lexer.Comma) {
			break
		}
	}
	if _, err := p.expect(lexer.RightParen); err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, p.errorf("table must define at least one column")
	}
	if primaryKey != "" {
		found := false
		for i := range columns {
			if columns[i].Name == primaryKey {
				columns[i].PrimaryKey = true
				found = true
			}
		}
		if !found {
			return nil, p.errorf("primary key column %q is not defined", primaryKey)
		}
	}
	return ast.CreateTable{Name: name, Columns: columns}, nil
}

func (p *Parser) columnDefinition() (ast.ColumnDef, error) {
	name, err := p.identifier()
	if err != nil {
		return ast.ColumnDef{}, err
	}
	typ := p.current()
	p.advance()
	var dataType ast.DataType
	switch typ.Type {
	case lexer.IntType:
		dataType = ast.Int
	case lexer.FloatType:
		dataType = ast.Float
	case lexer.TextType:
		dataType = ast.Text
	case lexer.BooleanType:
		dataType = ast.Boolean
	default:
		return ast.ColumnDef{}, p.errorAt(typ, "expected INT, FLOAT, TEXT, or BOOLEAN")
	}
	column := ast.ColumnDef{Name: name, Type: dataType}
	if p.match(lexer.Primary) {
		if _, err := p.expect(lexer.Key); err != nil {
			return ast.ColumnDef{}, err
		}
		column.PrimaryKey = true
	}
	return column, nil
}

func (p *Parser) dropTable() (ast.Statement, error) {
	p.advance()
	if _, err := p.expect(lexer.Table); err != nil {
		return nil, err
	}
	name, err := p.identifier()
	if err != nil {
		return nil, err
	}
	return ast.DropTable{Name: name}, nil
}

func (p *Parser) insert() (ast.Statement, error) {
	p.advance()
	if _, err := p.expect(lexer.Into); err != nil {
		return nil, err
	}
	table, err := p.identifier()
	if err != nil {
		return nil, err
	}
	var columns []string
	if p.match(lexer.LeftParen) {
		columns, err = p.identifierList()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.RightParen); err != nil {
			return nil, err
		}
	}
	if _, err := p.expect(lexer.Values); err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.LeftParen); err != nil {
		return nil, err
	}
	values, err := p.literalList()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.RightParen); err != nil {
		return nil, err
	}
	if len(columns) > 0 && len(columns) != len(values) {
		return nil, p.errorf("INSERT has %d columns but %d values", len(columns), len(values))
	}
	return ast.Insert{Table: table, Columns: columns, Values: values}, nil
}

func (p *Parser) selectQuery() (ast.Statement, error) {
	p.advance()
	query := ast.Select{}
	if p.match(lexer.Count) {
		if _, err := p.expect(lexer.LeftParen); err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.Star); err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.RightParen); err != nil {
			return nil, err
		}
		query.Count = true
	} else if p.match(lexer.Star) {
		query.Columns = []string{"*"}
	} else {
		columns, err := p.identifierList()
		if err != nil {
			return nil, err
		}
		query.Columns = columns
	}
	if _, err := p.expect(lexer.From); err != nil {
		return nil, err
	}
	var err error
	query.Table, err = p.identifier()
	if err != nil {
		return nil, err
	}
	if p.match(lexer.Where) {
		query.Where, err = p.expression()
		if err != nil {
			return nil, err
		}
	}
	if p.match(lexer.Order) {
		if _, err := p.expect(lexer.By); err != nil {
			return nil, err
		}
		query.OrderBy, err = p.identifier()
		if err != nil {
			return nil, err
		}
		if p.match(lexer.Desc) {
			query.Descending = true
		} else {
			p.match(lexer.Asc)
		}
	}
	if p.match(lexer.Limit) {
		tok, err := p.expect(lexer.Integer)
		if err != nil {
			return nil, err
		}
		limit, err := strconv.Atoi(tok.Value)
		if err != nil {
			return nil, p.errorAt(tok, "LIMIT is out of range")
		}
		query.Limit = &limit
	}
	return query, nil
}

func (p *Parser) update() (ast.Statement, error) {
	p.advance()
	table, err := p.identifier()
	if err != nil {
		return nil, err
	}
	if _, err := p.expect(lexer.Set); err != nil {
		return nil, err
	}
	var assignments []ast.Assignment
	for {
		column, err := p.identifier()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.Equal); err != nil {
			return nil, err
		}
		value, err := p.literal()
		if err != nil {
			return nil, err
		}
		assignments = append(assignments, ast.Assignment{Column: column, Value: value})
		if !p.match(lexer.Comma) {
			break
		}
	}
	if len(assignments) == 0 {
		return nil, p.errorf("UPDATE requires at least one assignment")
	}
	var where ast.Expr
	if p.match(lexer.Where) {
		where, err = p.expression()
		if err != nil {
			return nil, err
		}
	}
	return ast.Update{Table: table, Assignments: assignments, Where: where}, nil
}

func (p *Parser) delete() (ast.Statement, error) {
	p.advance()
	if _, err := p.expect(lexer.From); err != nil {
		return nil, err
	}
	table, err := p.identifier()
	if err != nil {
		return nil, err
	}
	var where ast.Expr
	if p.match(lexer.Where) {
		where, err = p.expression()
		if err != nil {
			return nil, err
		}
	}
	return ast.Delete{Table: table, Where: where}, nil
}

func (p *Parser) expression() (ast.Expr, error) { return p.orExpression() }

func (p *Parser) orExpression() (ast.Expr, error) {
	left, err := p.andExpression()
	if err != nil {
		return nil, err
	}
	for p.match(lexer.Or) {
		right, err := p.andExpression()
		if err != nil {
			return nil, err
		}
		left = ast.Logical{Operator: "OR", Left: left, Right: right}
	}
	return left, nil
}

func (p *Parser) andExpression() (ast.Expr, error) {
	left, err := p.comparison()
	if err != nil {
		return nil, err
	}
	for p.match(lexer.And) {
		right, err := p.comparison()
		if err != nil {
			return nil, err
		}
		left = ast.Logical{Operator: "AND", Left: left, Right: right}
	}
	return left, nil
}

func (p *Parser) comparison() (ast.Expr, error) {
	p.terms++
	if p.terms > 256 {
		return nil, p.errorf("WHERE exceeds 256 terms and groups")
	}
	if p.match(lexer.LeftParen) {
		p.depth++
		defer func() { p.depth-- }()
		if p.depth > 64 {
			return nil, p.errorf("WHERE nesting exceeds 64 groups")
		}
		inner, err := p.expression()
		if err != nil {
			return nil, err
		}
		if _, err := p.expect(lexer.RightParen); err != nil {
			return nil, err
		}
		return ast.Group{Inner: inner}, nil
	}
	column, err := p.identifier()
	if err != nil {
		return nil, err
	}
	operator := p.current()
	switch operator.Type {
	case lexer.Equal, lexer.NotEqual, lexer.Less, lexer.LessEqual, lexer.Greater, lexer.GreaterEqual:
		p.advance()
	default:
		return nil, p.errorf("expected comparison operator after column %q", column)
	}
	value, err := p.literal()
	if err != nil {
		return nil, err
	}
	return ast.Comparison{Left: column, Operator: operator.Value, Right: value}, nil
}

func (p *Parser) literalList() ([]ast.Literal, error) {
	var values []ast.Literal
	for {
		value, err := p.literal()
		if err != nil {
			return nil, err
		}
		values = append(values, value)
		if !p.match(lexer.Comma) {
			return values, nil
		}
	}
}

func (p *Parser) literal() (ast.Literal, error) {
	negative := p.match(lexer.Minus)
	tok := p.current()
	p.advance()
	sign := 1.0
	if negative {
		sign = -1
	}
	switch tok.Type {
	case lexer.String:
		if negative {
			return ast.Literal{}, p.errorAt(tok, "sign is only valid on numeric literals")
		}
		return ast.Literal{Value: tok.Value}, nil
	case lexer.Integer:
		text := tok.Value
		if negative {
			text = "-" + text
		}
		value, err := strconv.ParseInt(text, 10, 64)
		if err != nil { return ast.Literal{}, p.errorAt(tok, "integer literal is out of range") }
		return ast.Literal{Value: value}, nil
	case lexer.Float:
		value, err := strconv.ParseFloat(tok.Value, 64)
		if err != nil { return ast.Literal{}, p.errorAt(tok, "float literal is out of range") }
		return ast.Literal{Value: sign * value}, nil
	case lexer.True:
		if negative {
			return ast.Literal{}, p.errorAt(tok, "sign is only valid on numeric literals")
		}
		return ast.Literal{Value: true}, nil
	case lexer.False:
		if negative {
			return ast.Literal{}, p.errorAt(tok, "sign is only valid on numeric literals")
		}
		return ast.Literal{Value: false}, nil
	case lexer.Null:
		if negative {
			return ast.Literal{}, p.errorAt(tok, "sign is only valid on numeric literals")
		}
		return ast.Literal{IsNull: true}, nil
	default:
		return ast.Literal{}, p.errorAt(tok, "expected a literal value")
	}
}

func (p *Parser) identifierList() ([]string, error) {
	first, err := p.identifier()
	if err != nil {
		return nil, err
	}
	values := []string{first}
	for p.match(lexer.Comma) {
		next, err := p.identifier()
		if err != nil {
			return nil, err
		}
		values = append(values, next)
	}
	return values, nil
}

func (p *Parser) identifier() (string, error) {
	tok, err := p.expect(lexer.Identifier)
	if err != nil {
		return "", err
	}
	return tok.Value, nil
}

func (p *Parser) expect(typ lexer.Type) (lexer.Token, error) {
	if p.check(typ) {
		return p.advance(), nil
	}
	return lexer.Token{}, p.errorf("expected %s, got %q", typ, p.current().Value)
}

func (p *Parser) match(typ lexer.Type) bool {
	if p.check(typ) {
		p.advance()
		return true
	}
	return false
}
func (p *Parser) check(typ lexer.Type) bool { return p.current().Type == typ }
func (p *Parser) current() lexer.Token {
	if p.pos >= len(p.tokens) {
		return p.tokens[len(p.tokens)-1]
	}
	return p.tokens[p.pos]
}
func (p *Parser) advance() lexer.Token {
	tok := p.current()
	if p.pos < len(p.tokens)-1 {
		p.pos++
	}
	return tok
}
func (p *Parser) errorf(format string, args ...any) error {
	return p.errorAt(p.current(), fmt.Sprintf(format, args...))
}
func (p *Parser) errorAt(tok lexer.Token, msg string) error {
	return &Error{Line: tok.Line, Column: tok.Column, Msg: msg}
}

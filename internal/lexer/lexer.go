// Package lexer tokenizes the documented NexusDB SQL-like language.
package lexer

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

type Type uint8

const (
	Illegal Type = iota
	EOF
	Identifier
	Integer
	Float
	String
	Comma
	LeftParen
	RightParen
	Semicolon
	Star
	Minus
	Equal
	NotEqual
	Less
	LessEqual
	Greater
	GreaterEqual
	Create
	Table
	Drop
	Show
	Tables
	Describe
	Insert
	Into
	Values
	Select
	From
	Where
	And
	Or
	Order
	By
	Asc
	Desc
	Limit
	Update
	Set
	Delete
	Primary
	Key
	Count
	IntType
	FloatType
	TextType
	BooleanType
	True
	False
	Null
)

var names = map[Type]string{
	Illegal: "illegal", EOF: "end of input", Identifier: "identifier", Integer: "integer",
	Float: "float", String: "string", Comma: ",", LeftParen: "(", RightParen: ")",
	Semicolon: ";", Star: "*", Minus: "-", Equal: "=", NotEqual: "!=", Less: "<", LessEqual: "<=",
	Greater: ">", GreaterEqual: ">=", Create: "CREATE", Table: "TABLE", Drop: "DROP",
	Show: "SHOW", Tables: "TABLES", Describe: "DESCRIBE", Insert: "INSERT", Into: "INTO",
	Values: "VALUES", Select: "SELECT", From: "FROM", Where: "WHERE", And: "AND", Or: "OR",
	Order: "ORDER", By: "BY", Asc: "ASC", Desc: "DESC", Limit: "LIMIT", Update: "UPDATE",
	Set: "SET", Delete: "DELETE", Primary: "PRIMARY", Key: "KEY", Count: "COUNT",
	IntType: "INT", FloatType: "FLOAT", TextType: "TEXT", BooleanType: "BOOLEAN",
	True: "TRUE", False: "FALSE", Null: "NULL",
}

var keywords = map[string]Type{
	"CREATE": Create, "TABLE": Table, "DROP": Drop, "SHOW": Show, "TABLES": Tables,
	"DESCRIBE": Describe, "INSERT": Insert, "INTO": Into, "VALUES": Values,
	"SELECT": Select, "FROM": From, "WHERE": Where, "AND": And, "OR": Or,
	"ORDER": Order, "BY": By, "ASC": Asc, "DESC": Desc, "LIMIT": Limit,
	"UPDATE": Update, "SET": Set, "DELETE": Delete, "PRIMARY": Primary, "KEY": Key,
	"COUNT": Count, "INT": IntType, "INTEGER": IntType, "FLOAT": FloatType,
	"TEXT": TextType, "BOOLEAN": BooleanType, "BOOL": BooleanType,
	"TRUE": True, "FALSE": False, "NULL": Null,
}

type Token struct {
	Type   Type
	Value  string
	Line   int
	Column int
}

func (t Type) String() string {
	if name, ok := names[t]; ok {
		return name
	}
	return "token"
}

type Error struct {
	Line   int
	Column int
	Msg    string
}

func (e *Error) Error() string { return fmt.Sprintf("line %d, column %d: %s", e.Line, e.Column, e.Msg) }

type Lexer struct {
	input []rune
	pos   int
	line  int
	col   int
}

func New(input string) *Lexer { return &Lexer{input: []rune(input), line: 1, col: 1} }

const MaxInputBytes = 1 << 20
const MaxTokens = 16384

func Lex(input string) ([]Token, error) {
	if len(input) > MaxInputBytes {
		return nil, &Error{Line: 1, Column: 1, Msg: "query exceeds 1 MiB"}
	}
	return New(input).All()
}

func (l *Lexer) All() ([]Token, error) {
	var tokens []Token
	for {
		tok, err := l.Next()
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, tok)
		if len(tokens) > MaxTokens {
			return nil, &Error{Line: tok.Line, Column: tok.Column, Msg: "query exceeds token limit"}
		}
		if tok.Type == EOF {
			return tokens, nil
		}
	}
}

func (l *Lexer) Next() (Token, error) {
	l.skipSpaceAndComments()
	line, col := l.line, l.col
	if l.pos >= len(l.input) {
		return Token{Type: EOF, Line: line, Column: col}, nil
	}
	r := l.input[l.pos]
	if isIdentStart(r) {
		start := l.pos
		for l.pos < len(l.input) && isIdentPart(l.input[l.pos]) {
			l.advance()
		}
		value := string(l.input[start:l.pos])
		if typ, ok := keywords[strings.ToUpper(value)]; ok {
			return Token{Type: typ, Value: value, Line: line, Column: col}, nil
		}
		return Token{Type: Identifier, Value: value, Line: line, Column: col}, nil
	}
	if unicode.IsDigit(r) {
		start := l.pos
		for l.pos < len(l.input) && unicode.IsDigit(l.input[l.pos]) {
			l.advance()
		}
		typ := Integer
		if l.pos+1 < len(l.input) && l.input[l.pos] == '.' && unicode.IsDigit(l.input[l.pos+1]) {
			typ = Float
			l.advance()
			for l.pos < len(l.input) && unicode.IsDigit(l.input[l.pos]) {
				l.advance()
			}
		}
		value := string(l.input[start:l.pos])
		if typ == Integer {
			if magnitude, err := strconv.ParseUint(value, 10, 64); err != nil || magnitude > uint64(1)<<63 {
				return Token{}, &Error{Line: line, Column: col, Msg: "integer literal is out of range"}
			}
		} else if _, err := strconv.ParseFloat(value, 64); err != nil {
			return Token{}, &Error{Line: line, Column: col, Msg: "float literal is out of range"}
		}
		return Token{Type: typ, Value: value, Line: line, Column: col}, nil
	}
	if r == '\'' {
		l.advance()
		var value strings.Builder
		for l.pos < len(l.input) {
			if l.input[l.pos] == '\'' {
				l.advance()
				if l.pos < len(l.input) && l.input[l.pos] == '\'' {
					value.WriteRune('\'')
					l.advance()
					continue
				}
				return Token{Type: String, Value: value.String(), Line: line, Column: col}, nil
			}
			value.WriteRune(l.advance())
		}
		return Token{}, &Error{Line: line, Column: col, Msg: "unterminated string literal"}
	}
	var typ Type
	switch r {
	case ',':
		typ = Comma
	case '(':
		typ = LeftParen
	case ')':
		typ = RightParen
	case ';':
		typ = Semicolon
	case '*':
		typ = Star
	case '-':
		typ = Minus
	case '=':
		typ = Equal
	case '!':
		l.advance()
		if l.match('=') {
			return Token{Type: NotEqual, Value: "!=", Line: line, Column: col}, nil
		}
		return Token{}, &Error{Line: line, Column: col, Msg: "expected '=' after '!'"}
	case '<':
		l.advance()
		if l.match('=') {
			return Token{Type: LessEqual, Value: "<=", Line: line, Column: col}, nil
		}
		if l.match('>') {
			return Token{Type: NotEqual, Value: "<>", Line: line, Column: col}, nil
		}
		return Token{Type: Less, Value: "<", Line: line, Column: col}, nil
	case '>':
		l.advance()
		if l.match('=') {
			return Token{Type: GreaterEqual, Value: ">=", Line: line, Column: col}, nil
		}
		return Token{Type: Greater, Value: ">", Line: line, Column: col}, nil
	default:
		return Token{}, &Error{Line: line, Column: col, Msg: fmt.Sprintf("unexpected character %q", r)}
	}
	l.advance()
	return Token{Type: typ, Value: string(r), Line: line, Column: col}, nil
}

func (l *Lexer) skipSpaceAndComments() {
	for l.pos < len(l.input) {
		if unicode.IsSpace(l.input[l.pos]) {
			l.advance()
			continue
		}
		if l.input[l.pos] == '-' && l.pos+1 < len(l.input) && l.input[l.pos+1] == '-' {
			for l.pos < len(l.input) && l.input[l.pos] != '\n' {
				l.advance()
			}
			continue
		}
		return
	}
}

func (l *Lexer) advance() rune {
	r := l.input[l.pos]
	l.pos++
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

func (l *Lexer) match(want rune) bool {
	if l.pos >= len(l.input) || l.input[l.pos] != want {
		return false
	}
	l.advance()
	return true
}

func isIdentStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }
func isIdentPart(r rune) bool  { return isIdentStart(r) || unicode.IsDigit(r) }

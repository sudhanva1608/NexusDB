package lexer

import "testing"

func TestLexesKeywordsLiteralsAndOperators(t *testing.T) {
	tokens, err := Lex("SELECT name FROM students WHERE id >= -10 AND name <> 'Rahul''s' -- comment\n;")
	if err != nil {
		t.Fatal(err)
	}
	want := []Type{Select, Identifier, From, Identifier, Where, Identifier, GreaterEqual, Minus, Integer, And, Identifier, NotEqual, String, Semicolon, EOF}
	if len(tokens) != len(want) {
		t.Fatalf("got %d tokens, want %d: %#v", len(tokens), len(want), tokens)
	}
	for i, typ := range want {
		if tokens[i].Type != typ {
			t.Errorf("token %d type = %v, want %v", i, tokens[i].Type, typ)
		}
	}
	if tokens[12].Value != "Rahul's" {
		t.Fatalf("escaped string = %q", tokens[12].Value)
	}
	if tokens[14].Line != 2 || tokens[14].Column != 2 {
		t.Fatalf("EOF location = %d:%d, want 2:2", tokens[14].Line, tokens[14].Column)
	}
}

func TestLexErrorHasLineAndColumn(t *testing.T) {
	_, err := Lex("SELECT *\nFROM t @")
	lexErr, ok := err.(*Error)
	if !ok {
		t.Fatalf("error = %T %v, want *lexer.Error", err, err)
	}
	if lexErr.Line != 2 || lexErr.Column != 8 {
		t.Fatalf("error location = %d:%d, want 2:8", lexErr.Line, lexErr.Column)
	}
}

func TestLexRejectsUnterminatedAndOutOfRangeLiterals(t *testing.T) {
	for _, input := range []string{"SELECT 'unterminated", "SELECT 999999999999999999999999"} {
		if _, err := Lex(input); err == nil {
			t.Errorf("Lex(%q) succeeded, want error", input)
		}
	}
}

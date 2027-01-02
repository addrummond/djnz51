// Package parse builds syntax trees from preprocessed C. The caller can
// supply visible typedef names to disambiguate casts and parenthesized expressions.
package parse

import "fmt"

// Parser consumes Tokens from left to right. Err and Message identify
// the first failed production.
type Parser struct {
	raw        map[int]string
	tokenCount int
	scopes     []map[string]bool
	private    map[sourceName]bool
	Tokens     []Token
	Err        Token
	Message    string
	expected   string
	depth      int
}

func (p *Parser) Peek() Token {
	if len(p.Tokens) == 0 || p.Message != "" {
		return Token{}
	}
	return p.Tokens[0]
}

func (p *Parser) take(s string) bool {
	if p.Peek().Text != s {
		return false
	}
	p.Tokens = p.Tokens[1:]
	return true
}

func (p *Parser) fail(t Token, format string, args ...any) {
	if p.Message == "" {
		p.Err = t
		p.Message = fmt.Sprintf(format, args...)
	}
}

func (p *Parser) expect(s string) {
	if !p.take(s) && p.Message == "" {
		p.expected = s
		p.fail(p.Peek(), "expected %q", s)
	}
}

func (p *Parser) ident() Token {
	t := p.Peek()
	if !t.Identifier() {
		p.fail(t, "expected identifier, found %q", t.Text)
		return Token{}
	}
	p.Tokens = p.Tokens[1:]
	return t
}

func (p *Parser) enter() bool {
	if p.depth >= 512 {
		p.fail(p.Peek(), "nesting too deep")
		return false
	}
	p.depth++
	return true
}
func (p *Parser) leave() { p.depth-- }

func (p *Parser) push() { p.scopes = append(p.scopes, nil) }
func (p *Parser) pop()  { p.scopes = p.scopes[:len(p.scopes)-1] }

// sourceName identifies a spelling within one physical file of a unit.
type sourceName struct{ source, name string }

func (p *Parser) bind(t Token, alias bool) {
	if t.Text == "" {
		return
	}
	if len(p.scopes) == 0 {
		p.push()
	}
	i := len(p.scopes) - 1
	if p.scopes[i] == nil {
		p.scopes[i] = map[string]bool{}
	}
	p.scopes[i][t.Text] = alias
}

// typeKeyword recognizes a specifier or qualifier without consulting the lexical scope.
func typeKeyword(t Token) bool {
	switch t.Text {
	case "restrict", "_BitInt", "typeof", "typeof_unqual", "_Complex", "_Imaginary", "_Decimal32", "_Decimal64", "_Decimal128", "float", "__float24", "double", "_Atomic", "const", "volatile", "char", "__int24", "unsigned", "signed", "short", "int", "long", "bool", "_Bool", "void", "struct", "union", "enum":
		return true
	}
	return false
}

func (p *Parser) typeStart(t Token) bool {
	if typeKeyword(t) {
		return true
	}
	for i := len(p.scopes) - 1; i >= 0; i-- {
		if i == 0 && p.private[sourceName{t.Source, t.Text}] {
			return false
		}
		if alias, ok := p.scopes[i][t.Text]; ok {
			return alias
		}
	}
	return false
}

// Options configures a single translation unit.
type Options struct {
	Typedefs  []string // implementation-defined names visible before the first declaration
	TokenHint int      // optional capacity estimate from preprocessing
}

// Parse consumes a complete preprocessed source. Lexical diagnostics go to
// report and syntax errors stay on the affected declarations or clauses
// so clients can present them in source order.
func (o Options) Parse(src, file string, report func(Token, string)) *Unit {
	p := Parser{raw: map[int]string{}}
	p.Tokens = lex(src, file, report, p.raw, o.TokenHint)
	p.tokenCount = len(p.Tokens)
	for _, name := range o.Typedefs {
		p.bind(Token{Text: name}, true)
	}
	return p.Unit()
}

// Parse returns a syntax tree for valid preprocessed C or the first
// diagnostic from Options.ParseUnit. Names and types need not resolve.
func Parse(src, file string) (*Unit, error) {
	unit, diagnostics := Options{}.ParseUnit(src, file)
	if len(diagnostics) != 0 {
		return nil, diagnostics[0]
	}
	return unit, nil
}

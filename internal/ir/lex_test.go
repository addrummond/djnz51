package ir

import "github.com/addrummond/djnz51/internal/parse"

func (d *diagnostics) lex(s, file string) []token {
	return parse.Lex(s, file, func(t token, message string) { d.report(t, "%s", message) })
}

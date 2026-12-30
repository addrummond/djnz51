package parse

import "regexp"

// Check the spelling independently of target integer widths and rounding.
// Decimal floating constants require a point or exponent. Hexadecimal
// floating constants always require a binary exponent.
var number = regexp.MustCompile(
	`^(?:(?:0[xX][a-fA-F0-9]+|0[bB][01]+|0[0-7]*|[1-9][0-9]*)` +
		`(?:[uU](?:ll|LL|[lL]|wb|WB)?|(?:ll|LL|[lL]|wb|WB)[uU]?)?` +
		`|(?:(?:[0-9]+\.[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?|[0-9]+[eE][+-]?[0-9]+)(?:[fFlL]|d[fdl]|D[FDL])?` +
		`|0[xX](?:[a-fA-F0-9]+(?:\.[a-fA-F0-9]*)?|\.[a-fA-F0-9]+)[pP][+-]?[0-9]+[fFlL]?)$`)

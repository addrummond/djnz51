package parse

// Restart from the beginning of a failed declaration so that delimiters
// consumed by nested productions count towards the nesting depth.
func (p *Parser) synchronize(start []Token) {
	braces, header := 0, 0
	for i, t := range start {
		switch t.Text {
		case "":
			p.Tokens = start[i:]
			return
		case "(":
			if header > 0 || i > 0 && start[i-1].Text == "for" {
				header++
			}
		case ")":
			if header > 0 {
				header--
			}
		case "{":
			braces++
		case "}":
			braces--
			if braces <= 0 {
				p.Tokens = start[i+1:]
				p.take(";")
				return
			}
		case ";":
			if braces == 0 && header == 0 {
				p.Tokens = start[i+1:]
				return
			}
		}
	}
	p.Tokens = nil
}

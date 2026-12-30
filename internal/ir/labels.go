package ir

// Labels denote statements independently of the eventual instruction indices.
type labelSite struct {
	stmt   *checkedStatement
	id     token
	active []string
}

func (c *bodyChecker) label(s *checkedStatement) {
	s.kind = labelStmt
	id := s.at
	if c.targets == nil {
		c.targets = map[string]labelSite{}
	}
	if _, ok := c.targets[id.Text]; ok {
		c.fail(id, "duplicate label %q", id.Text)
		return
	}
	c.targets[id.Text] = labelSite{s, id, c.activeArrays()}
}

func (c *bodyChecker) resolveLabels() {
	for _, j := range c.jumps {
		target, ok := c.targets[j.id.Text]
		if !ok {
			c.errors.report(j.id, "undefined label %q", j.id.Text)
			continue
		}
		if entersArrayScope(j.active, target.active) {
			c.errors.report(j.id, "goto enters scope of variable-length array")
		}
		j.stmt.target = target.stmt
	}
}

type functionLabels struct {
	targets map[*checkedStatement]int
	jumps   map[int]*checkedStatement
}

func (p *lowerer) patchLabels() {
	for pc, label := range p.labels.jumps {
		target, ok := p.labels.targets[label]
		if !ok {
			panic("missing checked label")
		}
		p.fn.Code[pc].Target = target
	}
}

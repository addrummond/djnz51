package ir

func (p *lowerer) lowerStatement(n *checkedStatement) {
	if p.failed {
		return
	}
	t := n.at
	if r := n.region; r != nil {
		start := p.pc()
		defer func() {
			for pc := start; pc < p.pc(); pc++ {
				if p.fn.Code[pc].Region == nil {
					p.fn.Code[pc].Region = r
				}
			}
		}()
	}
	switch n.kind {
	case actionStmt:
		p.lowerAction(n.action)
	case blockStmt:
		p.lowerAction(n.action)
		for _, item := range n.items {
			p.lowerStatement(item)
		}
	case branchStmt:
		j := p.lowerTest(n.test)
		p.lowerStatement(n.body)
		if n.otherwise != nil {
			done := p.emit(Inst{Op: OpJmp, Line: t.Line})
			p.patch(j...)
			p.lowerStatement(n.otherwise)
			p.patch(done)
		} else {
			p.patch(j...)
		}
	case switchStmt:
		p.selection(n)
	case gotoStmt:
		if p.labels.jumps == nil {
			p.labels.jumps = map[int]*checkedStatement{}
		}
		p.labels.jumps[p.emit(Inst{Op: OpJmp, Line: t.Line})] = n.target
	case labelStmt, caseStmt, defaultStmt:
		if n.kind == labelStmt {
			if p.labels.targets == nil {
				p.labels.targets = map[*checkedStatement]int{}
			}
			p.labels.targets[n] = p.pc()
		} else {
			target := p.loop
			for target.selection == nil {
				target = target.outer
			}
			s := target.selection
			if n.kind == defaultStmt {
				s.fallback = p.pc()
			} else {
				s.cases = append(s.cases, switchCase{n.caseValue, p.pc(), t})
			}
		}
		if n.body != nil {
			p.lowerStatement(n.body)
		}
	case loopStmt:
		outer := p.loop
		p.loop = &loopTargets{outer: outer}
		p.lowerAction(n.action)
		header := p.pc()
		var exit []int
		if !n.postTest && n.test != nil {
			exit = p.lowerTest(n.test)
		}
		p.lowerStatement(n.body)
		p.patch(p.loop.continues...)
		if n.postTest {
			exit = p.lowerTest(n.test)
		}
		p.lowerAction(n.step)
		p.emit(Inst{Op: OpJmp, Target: header, Line: t.Line})
		p.patch(exit...)
		p.patch(p.loop.breaks...)
		p.loop = outer
	case metadataStmt:
		i := Inst{Op: OpMetadata, InstExtra: &InstExtra{Metadata: &n.metadata.label}, Dst: -1, Line: t.Line, Origin: t.File}
		for _, x := range n.metadata.values {
			i.Args = append(i.Args, p.lowerExpression(x))
		}
		p.emit(i)
	case requireStmt:
		p.require(t, n.test, n.assertionMessage)
	case breakStmt, continueStmt:
		target := p.loop
		j := p.emit(Inst{Op: OpJmp, Line: t.Line})
		if n.kind == breakStmt {
			target.breaks = append(target.breaks, j)
		} else {
			for target.selection != nil {
				target = target.outer
			}
			target.continues = append(target.continues, j)
		}
	case returnStmt:
		x := -1
		if v := n.action.checked; v != nil {
			if p.signature.callbackResult != nil {
				x = p.lowerCallback(v, p.signature.name+".result")
			} else {
				x = p.lowerExpression(v)
				if v.pointer != nil {
					x = p.address(v.base, x, v.at)
				}
			}
		} else if result := n.action.record; result != nil {
			src := p.lowerRecord(result)
			x = p.load(p.paramSlot(len(p.signature.params)-1), t)
			p.copyRecord(recordRef{p.signature.recordType().layout(), x}, src, t)
		}
		if p.fn.Ret != Void && p.signature.callbackResult == nil && p.signature.tag == "" && p.signature.stored == 0 {
			if p.boolReturn {
				x = p.boolean(x, t)
			}
			x = p.convert(x, p.fn.Ret, t)
		}
		p.emit(Inst{Op: OpRet, X: x, Line: t.Line})
	default:
		panic("missing statement plan")
	}
}

type loopTargets struct {
	outer             *loopTargets
	selection         *switchTargets
	breaks, continues []int
}

func (p *lowerer) lowerAction(a checkedAction) {
	for _, l := range a.locals {
		p.lowerTypeEffects(l.effects)
		d := l.object
		// A scalar constexpr read lowers to a literal. Only an address
		// use needs an automatic slot and its initialization.
		if l.effectsOnly || d.constant != nil && d.tag == "" && !d.constant.addressed {
			continue
		}
		p.defineObject(d)
		if l.copyParam {
			p.copyRecord(directRecord(d), recordRef{p.signature.formalType(l.parameter).record.layout(), p.load(p.paramSlot(l.parameter), d.pos)}, d.pos)
		}
		if l.record != nil {
			p.copyRecord(directRecord(d), p.lowerRecord(l.record), d.pos)
		}
		if len(l.writes) > 0 {
			p.lowerWrites(d, l.writes)
		}
	}
	if a.checked != nil {
		p.lowerExpression(a.checked)
	}
	if a.asm != nil {
		p.lowerAssembly(a.asm)
	}
	if a.cursor != nil {
		p.lowerCursor(a.cursor)
	}
}

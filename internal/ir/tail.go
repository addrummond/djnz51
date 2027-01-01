package ir

// Expose tail calls before self-recursion, component lowering and instruction
// selection. Only replace the call's own fallthrough. Other paths can still
// reach a shared return through their original stores and jumps.
func (f *Func) forwardTailReturns() {
	var targets []bool
	var private map[string]string
	isPrivate := func(name string) bool {
		if private == nil {
			// Before specialization a local can escape only through
			// an address or argument in its defining function.
			private = (&Program{Funcs: []Func{*f}}).PrivateScalars()
		}
		return private[name] == f.Name
	}
	for pc, call := range f.Code {
		if call.Op != OpCall || f.Code[pc+1].Op == OpRet {
			continue
		}
		if call.Dst < 0 && f.Ret != Void || call.Dst >= 0 && f.Temps[call.Dst] != f.Ret {
			continue
		}
		if targets == nil {
			targets = make([]bool, len(f.Code))
			for _, i := range f.Code {
				if i.Op == OpJmp || i.Op == OpJz {
					targets[i.Target] = true
				}
			}
		}
		if targets[pc+1] {
			continue
		}
		if ret, ok := f.forwardedReturn(pc, isPrivate); ok {
			ret.X = call.Dst
			f.Code[pc+1] = ret
		}
	}
}

// Follow a single result through forward jumps and private store/load
// pairs, including the join of a conditional expression.
func (f *Func) forwardedReturn(pc int, isPrivate func(string) bool) (Inst, bool) {
	x, slot := f.Code[pc].Dst, ""
	for pc++; pc < len(f.Code); pc++ {
		i := f.Code[pc]
		switch i.Op {
		case OpJmp:
			if i.Target <= pc {
				return Inst{}, false
			}
			pc = i.Target - 1
		case OpConv:
			if x < 0 || slot != "" || i.X != x || i.IntToPtr {
				return Inst{}, false
			}
			// Integer promotions preserve the low result bytes.
			t := f.Temps[i.Dst]
			if t != f.Ret && (t.real() || f.Ret.real() || t.Width() < f.Ret.Width()) {
				return Inst{}, false
			}
			x = i.Dst
		case OpStore:
			if x < 0 || slot != "" || i.X != x || !isPrivate(i.Name) {
				return Inst{}, false
			}
			slot = i.Name
		case OpLoad:
			if slot == "" || i.Name != slot || f.Temps[i.Dst] != f.Temps[x] {
				return Inst{}, false
			}
			x, slot = i.Dst, ""
		case OpRet:
			return i, slot == "" && i.X == x
		default:
			return Inst{}, false
		}
	}
	return Inst{}, false
}

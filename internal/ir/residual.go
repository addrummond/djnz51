package ir

import "maps"

// specialize follows the known path of a small helper. Unknown
// parameters refer to the caller's already evaluated temporaries, so a
// volatile argument is read exactly once even if the helper uses it twice.
func (e *evaluator) specialize(call Inst, actual []evalValue, temps *[]Type, mem evalMemory) ([]Inst, bool) {
	f := e.funcs[call.Name]
	if f == nil || len(f.Code) > 128 || f.Recursion != nil {
		return nil, false
	}
	// An apply function can read a private plan and access SFRs. Emit
	// each SFR operation at the call site, in the original order.
	apply := call.Dst < 0 && len(call.Args) == 1 && actual[call.Args[0]].base != ""
	if !apply && (call.Dst < 0 || len(f.Locals) > 0) {
		return nil, false
	}
	path := evalPath{evaluator: e, f: f, mode: inlineCall, args: make([]evalValue, len(call.Args)), site: call, temps: *temps}
	known, unknown := false, false
	for k, id := range call.Args {
		if !apply && actual[id].base != "" || call.baseAt(k) != "" {
			return nil, false
		}
		path.args[k] = actual[id]
		if actual[id].known {
			known = true
		} else {
			unknown = true
		}
	}
	if !known || !apply && !unknown {
		return nil, false
	}
	if apply {
		path.mem = maps.Clone(mem)
	}
	result, ok := path.run()
	if !ok || result.base != "" {
		return nil, false
	}
	if apply {
		if len(path.code) == 0 || path.code[len(path.code)-1].Op != OpStore {
			return nil, false
		}
	} else {
		ret := Inst{Op: OpConst, Value: result.bits, Dst: call.Dst, Line: call.Line, Origin: call.Origin}
		if !result.known {
			ret.Op = OpConv
			ret.X = path.returnID
		}
		path.code = append(path.code, ret)
	}
	*temps = path.temps
	return path.code, true
}

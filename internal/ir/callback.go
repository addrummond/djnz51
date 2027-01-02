package ir

import (
	"fmt"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/parse"
)

// Callback identities are whole-program constants. Zero denotes null.
// Edges connect storage locations (including formal parameters), never
// arbitrary integers or object addresses.
type callbackGraph struct {
	records []structParam
	ids     map[string]uint64
	targets map[string]*declaration
	flows   []callbackFlow
	sites   map[string]*declaration
}

type callbackFlow struct {
	owner, dst, src, target string
}

func newCallbacks() *callbackGraph {
	return &callbackGraph{targets: map[string]*declaration{}, ids: map[string]uint64{}, sites: map[string]*declaration{}}
}

func (p *frontend) callbackSignature(spec declaration, op *parse.Operator) declaration {
	at := op.At
	sig := &declaration{layers: spec.layers, callbackResult: spec.callback, source: spec.source, typ: spec.typ, boolean: spec.boolean, tag: spec.tag, fields: spec.fields, row: spec.row, stored: spec.stored, pointee: spec.pointee, record: spec.record, atomicTarget: spec.atomicTarget, function: true, pos: at}
	if sig.tag != "" {
		sig.typ = p.pointerType()
	}
	p.pushScope()
	sig.params, _ = p.parameters(sig, op)
	p.popScope()
	sig.unspecified = len(op.Params) == 0 && !op.Variadic
	sig.ctype = sig.functionType(spec.sourceType())
	sig.readOnly, sig.volatile = spec.readOnly, spec.volatile
	for k := range sig.params {
		if sig.formalType(k).stored != 0 {
			sig.params[k] = p.pointerType()
		}
	}
	return declaration{ctype: sig.ctype.pointer(), typ: Uint, callback: sig}
}

func sameCallback(a, b *declaration) bool {
	return anonymousRecords(nil).sameCallback(a, b)
}

func (r anonymousRecords) sameCallback(a, b *declaration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.compatibleWith(*b, r)
}

// The calling convention for a callback must be independent of the
// caller's array bases. Request full addresses on every matching target.
func (p *frontend) callbackTarget(n *parse.Expr, sig *declaration, dst string, x *checkedExpr, at token) uint64 {
	if x == nil {
		x = p.checkCallback(n, sig, 0)
	}
	if x == nil || x.cb.target == nil && x.kind != exLiteral {
		p.fail(at, "expected compatible callback target or null")
		return 0
	}
	if x.kind == exLiteral {
		return 0
	}
	return p.module.staticTarget(x.cb.target, dst, x.at)
}

func (p *lowerer) registerTarget(fn declaration, dst, owner string, id token) uint64 {
	for k := range fn.params {
		if fn.formalType(k).stored != 0 {
			p.addresses.require(formal(fn.name, k))
		}
	}
	g := p.callbacks
	if g.ids[fn.name] == 0 {
		if len(g.ids) >= 65535 {
			p.fail(id, "too many callback targets")
			return 0
		}
		g.targets[fn.name] = &fn
		g.ids[fn.name] = uint64(len(g.ids) + 1)
	}
	if dst != "" {
		g.flows = append(g.flows, callbackFlow{owner: owner, dst: dst, target: fn.name})
	}
	return g.ids[fn.name]
}

// Copies of a record retain the member identity. Corresponding anonymous
// types in separate units may have different generated tags. Union views
// can also reach the same selector through different nested member paths.
func (g *callbackGraph) recordSlots(s structParam, records anonymousRecords) {
	var prev []field
	if _, anon := records[s.tag]; anon {
		for _, other := range g.records {
			if records.sameTag(s.tag, other.tag) {
				prev = other.fields
				break
			}
		}
		g.records = append(g.records, s)
	}
	offsets := map[int]field{}
	for k, f := range s.fields {
		if f.slot == nil || f.slot.callback == nil {
			continue
		}
		if prev != nil && prev[k].callbackKey != f.callbackKey {
			g.alias("", prev[k].callbackKey, f.callbackKey)
		}
		if !s.fields[0].union {
			continue
		}
		if u, ok := offsets[f.offset]; ok && u.callbackKey != f.callbackKey {
			g.alias("", f.callbackKey, u.callbackKey)
		}
		offsets[f.offset] = f
	}
}

// Compute reachability and callback target sets together. An assignment
// in a newly reachable target can expose another target anywhere in the
// graph. Merge control-flow paths but keep unrelated slots separate.
func (g *callbackGraph) resolve(prog *Program, records anonymousRecords, stdio map[string]declaration) error {
	if len(g.sites) == 0 {
		return nil
	}
	known := g.knownSelectors(prog)
	live := map[string]bool{"": true, "main": true}
	for _, name := range prog.ThreadRoots {
		live[name] = true
	}
	for _, name := range prog.Interrupts {
		live[name] = true
	}
	sets := map[string]map[string]bool{}
	// A call-site proof must guide both reachability and code generation.
	candidates := func(i *Inst) map[string]bool {
		if targets := known[i]; targets != nil {
			return targets
		}
		return sets[i.Name]
	}
	for changed := true; changed; {
		changed = false
		add := func(set map[string]bool, name string) {
			if !set[name] {
				set[name] = true
				changed = true
			}
		}
		// A provider reached through stdio may itself call a callback.
		for name, provider := range stdio {
			if live[name] {
				add(live, provider.name)
			}
		}
		for _, edge := range g.flows {
			if !live[edge.owner] {
				continue
			}
			dst := "callback." + edge.dst
			if sets[dst] == nil {
				sets[dst] = map[string]bool{}
			}
			// An explicit null argument has neither a source slot nor a
			// function name. Propagate it through aliases like other values.
			if edge.src == "" {
				add(sets[dst], edge.target)
			} else {
				for target := range sets["callback."+edge.src] {
					add(sets[dst], target)
				}
			}
		}
		for _, f := range prog.Funcs {
			if !live[f.Name] {
				continue
			}
			for pc := range f.Code {
				i := &f.Code[pc]
				if i.Op != OpCall {
					continue
				}
				if g.sites[i.Name] == nil {
					add(live, i.Name)
				} else {
					for target := range candidates(i) {
						if target == "" || !records.sameCallback(g.targets[target], g.sites[i.Name]) {
							continue
						}
						add(live, target)
						// A returned callback flows from each possible target to
						// the result slot of this particular dispatch.
						if g.sites[i.Name].callbackResult != nil {
							dst := "callback." + i.Name + ".result"
							if sets[dst] == nil {
								sets[dst] = map[string]bool{}
							}
							src := "callback." + target + ".result"
							for candidate := range sets[src] {
								add(sets[dst], candidate)
							}
							if g.sites[i.Name].stored != 0 {
								if sets[src] == nil {
									sets[src] = map[string]bool{}
								}
								for candidate := range sets[dst] {
									add(sets[src], candidate)
								}
							}
						}
						// Forward callback arguments from a dispatch site to each
						// possible callee before computing the next reachability round.
						for k := range g.sites[i.Name].params {
							if g.sites[i.Name].formalType(k).callback == nil {
								continue
							}
							dst := "callback." + formal(target, k) + ".value"
							if sets[dst] == nil {
								sets[dst] = map[string]bool{}
							}
							src := "callback." + formal(i.Name, k) + ".value"
							for candidate := range sets[src] {
								add(sets[dst], candidate)
							}
							if g.sites[i.Name].formalType(k).stored != 0 {
								if sets[src] == nil {
									sets[src] = map[string]bool{}
								}
								for candidate := range sets[dst] {
									add(sets[src], candidate)
								}
							}
						}
					}
				}
			}
		}
	}
	if len(prog.ThreadRoots) > 0 {
		prog.trimThreadRuntime(live)
	}
	// Identical target sets imply identical signatures. Reuse the
	// dispatch code even if a table entry was copied into another slot.
	dispatchers := map[string]string{}
	for _, f := range prog.Funcs {
		if !live[f.Name] {
			continue
		}
		for pc := range f.Code {
			i := &f.Code[pc]
			sig := g.sites[i.Name]
			if i.Op != OpCall || sig == nil {
				continue
			}
			var targets []string
			for name := range candidates(i) {
				// Erased callback arrays can hold dissimilar signatures. Only
				// compatible targets are callable after converting back.
				if name != "" && records.sameCallback(g.targets[name], sig) {
					targets = append(targets, name)
				}
			}
			switch len(targets) {
			case 0:
				// A guarded call can have only null inputs. Keep the guard
				// and trap if execution actually reaches the invalid call.
				if candidates(i)[""] {
					*i = Inst{Op: OpJmp, Target: pc, Line: i.Line, InstExtra: &InstExtra{TrapReason: "null callback"}}
					continue
				}
				return fmt.Errorf("%s:%d: no known callback target for %s", f.Name, i.Line, i.Name)
			case 1:
				i.Name = targets[0]
				i.Args = i.Args[:len(i.Args)-1]
			default:
				slices.Sort(targets)
				key := strings.Join(targets, ",")
				if dispatchers[key] == "" {
					dispatchers[key] = i.Name
					prog.Funcs = append(prog.Funcs, g.dispatch(i.Name, sig, targets, i.Line, prog.pointerType()))
				}
				i.Name = dispatchers[key]
			}
		}
	}
	return nil
}

// Each arm is a normal direct call. The ordinary recursion, interrupt
// ownership, frame overlay and stack analyses see the complete graph.
func (g *callbackGraph) dispatch(name string, sig *declaration, targets []string, line int, ptr Type) Func {
	// The selector is always last. Dropping it for a singleton leaves
	// the exact direct-call ABI, including a caller-owned result buffer.
	params := slices.Clone(sig.params)
	if sig.variadic {
		params = append(params, ptr)
	}
	if sig.tag != "" {
		params = append(params, sig.typ)
	}
	f := Func{Name: name, Internal: true, Params: append(params, Uint), Ret: sig.typ}
	p := lowerer{fn: &f}
	param := func(k int) int { return p.value(f.Params[k], Inst{Op: OpParam, Value: uint64(k), Line: line}) }
	for j, target := range targets {
		branch := -1
		if j+1 < len(targets) {
			selector := param(len(params))
			id := p.value(Uint, Inst{Op: OpConst, Value: g.ids[target], Line: line})
			eq := p.value(Int, Inst{Op: OpEq, X: selector, Y: id, Line: line})
			branch = p.emit(Inst{Op: OpJz, X: eq, Line: line})
		}
		var args []int
		for k := range params {
			args = append(args, param(k))
		}
		result := p.value(sig.typ, Inst{Op: OpCall, Name: target, Args: args, Line: line})
		p.emit(Inst{Op: OpRet, X: result, Line: line})
		if branch >= 0 {
			p.patch(branch)
		}
	}
	return f
}

// A pointer to a callback slot permits both reading the old target and
// replacing it. Propagate both directions while the alias is reachable.
func (g *callbackGraph) alias(owner, a, b string) {
	g.flows = append(g.flows, callbackFlow{owner: owner, dst: a, src: b}, callbackFlow{owner: owner, dst: b, src: a})
}

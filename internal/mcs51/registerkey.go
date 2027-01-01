package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
)

// registerKey prices survey links and bounds unscheduled inline trials.
// Exclude bank relocation, fixed data and interrupt scheduling.
// Include the inputs to copy reuse and liveness as well as the lowered
// code. Source identities affect listings only. The winning program is
// always rebuilt with current operands and origins.
//
// Before register optimization fewer immediates are interchangeable
// than in scoreKey. ADD #imm has special rewrites for 0, 1 and 255.
// MOV direct,#imm can supply a literal for copy reuse or a divisor,
// which observe zero and equality across destinations. SP's encoding
// remains special for outlining. Keep all other immediate operations
// literal, including loads of registers and A. These can turn into
// direct stores or additions during forwarding. ADDC can turn into ADD.
// Pin their values in both classes so these new instructions cannot
// create or destroy a match with an existing instruction.
//
// Promotion can turn MOV direct,#imm into MOV Rn,#imm and then ADD
// #imm. Keep the stores literal in promoted trials and return the set
// of pinned additions. Save a bound only if every forwarded addition
// is in that set.
func (a *Asm) registerKey(p *ir.Program, m Map, slots map[string]frame, facts []*functionFacts, promoted bool, borrowed borrowedParams) (digest, byteSet, bool) {
	if len(slots) != len(p.Funcs) {
		return digest{}, byteSet{}, false
	}
	var pinned byteSet
	pinned.include(0)
	pinned.include(1)
	pinned.include(255)
	pinned.include(0x81)
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.localCode || n.fixup() != nil || n.longBranch || n.pageBranch || n.via != 0 {
			return digest{}, byteSet{}, false
		}
		switch n.op {
		case opADDI:
			if len(n.args) != 1 {
				return digest{}, byteSet{}, false
			}
		case opMOVDI:
			if len(n.args) != 2 {
				return digest{}, byteSet{}, false
			}
			if n.args[0] >= 8 {
				continue
			}
			fallthrough
		case opMOVAI, opMOVRI, opADDCI:
			if len(n.args) == 0 {
				return digest{}, byteSet{}, false
			}
			pinned.include(n.args[len(n.args)-1] & 255)
		}
	}
	b, _ := layoutBuffers.Get().([]byte)
	defer func() {
		if cap(b) <= 4<<20 {
			layoutBuffers.Put(b[:0])
		}
	}()
	b = slices.Grow(b[:0], len(a.nodes)*14)
	if promoted {
		b = append(b, "register-inline"...)
		b = binary.AppendVarint(b, int64(m.Stack))
		b = binary.AppendVarint(b, int64(m.HelperStack))
	} else {
		b = append(b, "register-survey"...)
	}
	put := func(s string) { b = binary.AppendUvarint(b, uint64(len(s))); b = append(b, s...) }
	num := func(i int) { b = binary.AppendVarint(b, int64(i)) }
	mask := func(s byteSet) {
		for _, v := range s {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
	}
	num(m.Device().FlashBytes)
	num(a.foregroundBanks)
	b = append(b, boolValue(a.extended), boolValue(a.skipPeephole))
	num(len(m.Interrupts))
	for _, irq := range m.Interrupts {
		put(irq.Handler)
		num(irq.Priority)
		num(irq.Bank)
		b = append(b, boolValue(irq.FirmwareManaged))
	}
	inputs := make(map[string]byteSet, len(p.Funcs))
	var frames map[string]frame
	if promoted {
		frames = slots
	}
	mask(registerInputs(p, m, facts, frames, inputs))
	num(len(p.Funcs))
	for j := range p.Funcs {
		f := &p.Funcs[j]
		put(f.Name)
		num(m.FrameBase[f.Name])
		fr, ok := slots[f.Name]
		if !ok {
			return digest{}, byteSet{}, false
		}
		b = append(b, byte(f.Ret), boolValue(fr.helperRoom))
		mask(inputs[f.Name])
		if promoted {
			// registerInputs records live bytes as a set. The alternative
			// calling convention also observes their argument positions.
			num(f.AccessWeight)
			num(len(f.Params))
			for k, t := range f.Params {
				b = append(b, byte(t), boolValue(borrowed[f.Name][k]))
				num(fr.params[k])
			}
			b = append(b, boolValue(slices.ContainsFunc(f.Code, func(i ir.Inst) bool { return i.Assembly() != nil })))
		}
	}
	var ids [2][256]byte
	var next [2]byte
	for j := range a.nodes {
		n := &a.nodes[j]
		flags := boolValue(n.marker) | boolValue(n.trap() != "")<<1 | boolValue(n.caseFirst)<<2 |
			boolValue(n.carryLoad)<<3 | boolValue(n.caseTest)<<4 | boolValue(n.bitTest)<<5 |
			boolValue(n.preservesRegisters)<<6 | boolValue(n.inline() != nil)<<7
		b = append(b, byte(n.kind), byte(n.op), n.callLive, n.shiftMask, flags)
		if code := n.inline(); code != nil {
			mask(code.reads)
			mask(code.touched)
			num(len(code.data))
			b = append(b, code.data...)
		}
		if promoted {
			b = append(b, boolValue(n.hotReg))
		}
		put(n.label)
		if n.kind == orgNode {
			num(n.org)
		}
		if n.kind != instructionNode {
			continue
		}
		if n.op == opCALL || n.op == opLCALL {
			num(m.FrameBase[n.label])
		}
		num(len(n.args))
		if n.op == opADDI || !promoted && n.op == opMOVDI && n.args[0] >= 8 {
			group := 0
			if n.op == opMOVDI {
				group = 1
				num(n.args[0])
			}
			v := n.args[group]
			if uint(v) > 255 {
				return digest{}, byteSet{}, false
			}
			if !pinned.has(v) {
				if ids[group][v] == 0 {
					next[group]++
					ids[group][v] = next[group]
				}
				// Class numbers cannot collide with literal byte values.
				v = 256 + int(ids[group][v])
			}
			num(v)
		} else {
			for _, v := range n.args {
				num(v)
			}
		}
	}
	return sha256.Sum256(b), pinned, true
}

package mcs51

import (
	"crypto/sha256"
	"encoding/binary"
	"slices"

	"github.com/addrummond/djnz51/internal/ir"
)

// registerKey prices only ordinary survey links without promotion,
// scheduling, bank relocation, fixed data or an interrupt scheduler.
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
func (a *Asm) registerKey(p *ir.Program, m Map, slots map[string]frame, facts []*functionFacts) (digest, bool) {
	if len(slots) != len(p.Funcs) {
		return digest{}, false
	}
	var pinned [256]bool
	pinned[0], pinned[1], pinned[255], pinned[0x81] = true, true, true, true
	for j := range a.nodes {
		n := &a.nodes[j]
		if n.localCode || n.fixup() != nil || n.longBranch || n.pageBranch || n.via != 0 {
			return digest{}, false
		}
		switch n.op {
		case opADDI:
			if len(n.args) != 1 {
				return digest{}, false
			}
		case opMOVDI:
			if len(n.args) != 2 {
				return digest{}, false
			}
			if n.args[0] >= 8 {
				continue
			}
			fallthrough
		case opMOVAI, opMOVRI, opADDCI:
			if len(n.args) == 0 {
				return digest{}, false
			}
			pinned[byte(n.args[len(n.args)-1])] = true
		}
	}
	b, _ := layoutBuffers.Get().([]byte)
	defer func() {
		if cap(b) <= 4<<20 {
			layoutBuffers.Put(b[:0])
		}
	}()
	b = slices.Grow(b[:0], len(a.nodes)*14)
	b = append(b, "register-survey"...)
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
	mask(registerInputs(p, m, facts, nil, inputs))
	num(len(p.Funcs))
	for j := range p.Funcs {
		f := &p.Funcs[j]
		put(f.Name)
		num(m.FrameBase[f.Name])
		fr, ok := slots[f.Name]
		if !ok {
			return digest{}, false
		}
		b = append(b, byte(f.Ret), boolValue(fr.helperRoom))
		mask(inputs[f.Name])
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
		if n.op == opADDI || n.op == opMOVDI && n.args[0] >= 8 {
			group := 0
			if n.op == opMOVDI {
				group = 1
				num(n.args[0])
			}
			v := n.args[group]
			if uint(v) > 255 {
				return digest{}, false
			}
			if !pinned[v] {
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
	return sha256.Sum256(b), true
}

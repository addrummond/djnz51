package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestVolatileArraySpillReinitializes(t *testing.T) {
	m := buildTestImage(t, `
	volatile unsigned result;
	unsigned step(void) {
		volatile unsigned char a[121] = { [120] = 21 };
		return a[120]++;
	}
	void main(void) {
		result = step();
		result += step();
	}`)
	m.start()
	m.until("@halt")
	if got := m.read("result"); got != 42 {
		t.Fatalf("two initializations produced %d", got)
	}
}

func TestVolatileSpillAcrossCall(t *testing.T) {
	for _, target := range []string{"efm8ub2", "efm8lb1"} {
		t.Run(target, func(t *testing.T) {
			m := deviceMachine(t, target, `
			volatile unsigned index, result;
			union Packet {
				unsigned char bytes[700];
				unsigned words[350];
			};
			void update(volatile unsigned char *p) {
				volatile union Packet packet;
				packet.words[index] = 0x152a;
				*p += packet.bytes[2*index + 1];
			}
			void main(void) {
				volatile unsigned char a[700];
				a[index] = 21;
				update(&a[index]);
				result = a[index];
			}`)
			if !stackFits(m.out.Map) || m.out.Map.Placement.ExternalEnd < 1400 {
				t.Fatal(m.out.Map)
			}
			m.start()
			m.write("index", 300)
			m.until("@halt")
			if got := m.read("result"); got != 42 {
				t.Fatalf("overlapping caller, callee or union storage: %d", got)
			}
		})
	}
}

func TestSpillPreservesAggregateAliases(t *testing.T) {
	p := &ir.Program{Funcs: []ir.Func{{
		Locals: []ir.Global{
			{Name: "word", Type: ir.Uint, Volatile: true},
			{Name: "low", Type: ir.Byte},
			{Name: "flag", Type: ir.Byte, Volatile: true},
			{Name: "$arg", Type: ir.Byte},
		},
		Objects: []ir.Object{{Name: "u", Members: []string{"word", "low"}, Union: true, Size: 2}},
	}}}
	q := spillLocals(p)
	if q == nil || len(q.Globals) != 2 || len(q.Objects) != 1 || !q.Objects[0].Union || !q.Globals[0].Volatile ||
		len(q.Funcs[0].Locals) != 2 || q.Funcs[0].Locals[0].Name != "flag" || q.Funcs[0].Locals[1].Name != "$arg" {
		t.Fatal(q)
	}
	if len(p.Funcs[0].Locals) != 4 || len(p.Funcs[0].Objects) != 1 || spillLocals(q) != nil {
		t.Fatal("mutated source or attempted to spill frame-only locals")
	}
}

package mcs51

import (
	"bytes"
	"path/filepath"
	"slices"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/sim"
)

// Put a four-byte object across a CODE page boundary. Read it using the
// same dispatch as two RAM values that share the same low address byte.
func TestIndirectWideDispatch(t *testing.T) {
	const (
		command  = 0x20
		response = 0x21
		ptr      = 0x22
		sample   = ptr + 1
		value    = 0x30
	)
	var a Asm
	ram := []byte{0x17, 0x26, 0x35, 0x44, 0xfb, 0xca, 0x01, 0x05}
	code := []byte{0x0a, 0x29, 0x60, 0x31}
	a.Emit("MOVdi", ptr, 0xfc)
	for k, page := range []int{internalPage, externalPage} {
		a.Emit("MOVdi", ptr+1, page)
		indirect(&a, []string{"internalWrite", "externalWrite"}[k], ptr, literalBase+4*k, 4, true, 0, 0, nil)
	}
	useLiterals(a.nodes, ram)
	a.Label("ready")
	a.Emit("MOVad", command)
	a.Jump("CJNE", "read", int(sim.Finish))
	a.Label("done")
	a.Jump("SJMP", "done")
	a.Label("read")
	// RAM uses 0xfc. CODE starts at 0x02fe and ends at 0x0301.
	a.Emit("MOVdi", ptr, 0xfc)
	a.Emit("MOVad", sample)
	a.Jump("CJNE", "dispatch", 2)
	a.Emit("MOVdi", ptr, 0xfe)
	a.Label("dispatch")
	indirect(&a, "readWord", ptr, value, 4, false, anySpace, 0, nil)
	a.Emit("MOVad", command)
	a.Emit("ADDI", value-4)
	a.Emit("MOVda", 0)
	a.Emit("MOVD@R0", response)
	a.Jump("SJMP", "ready")
	a.Org(0x2fe)
	a.table(ir.Table{Name: "bytes", Data: code})
	img, syms, _, err := a.Build()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "dispatch.hex")
	out := Output{Image: img}
	if err := out.Write(path); err != nil {
		t.Fatal(err)
	}
	box := sim.Mailbox{Ready: uint16(syms["ready"]), Done: uint16(syms["done"]), Command: command, Sample: sample, Response: response}
	var cmds []sim.Command
	for _, page := range []byte{internalPage, externalPage, 2} {
		for k := range byte(4) {
			cmds = append(cmds, sim.Command{Command: 4 + k, Sample: page})
		}
	}
	cmds = append(cmds, sim.Command{Command: sim.Finish})
	got, err := sim.Run(path, box, cmds)
	if err != nil {
		t.Fatal(err)
	}
	if want := append(ram, code...); !bytes.Equal(got, want) {
		t.Fatalf("got %x want %x", got, want)
	}
}

// A pointer formed from a record's first field makes every sibling
// reachable. The caller may update either field through that address.
func TestRecordPointerAliasFacts(t *testing.T) {
	p, err := ir.Parse([]byte(`
 struct Record {unsigned char tag; unsigned int n; unsigned char *cursor;};
 unsigned char buffer[2], output;
 unsigned int take(unsigned int value){return value;}
 void main(void){
   struct Record record;
   record.n=7;
   record.cursor=buffer;
   output=take(record.n)+*record.cursor;
 }
 `))
	if err != nil {
		t.Fatal(err)
	}
	var name string
	var pc int
	for j, f := range p.Funcs {
		if f.Name != "main" {
			continue
		}
		obj := f.Objects[0]
		name = obj.Members[1]
		for k, i := range f.Code {
			if i.Op == ir.OpIndLoad {
				pc = k
			}
		}
		// Materialize an address after the direct uses. Alias analysis must
		// cover all accesses, regardless of the instruction traversal order.
		zero := len(f.Temps)
		f.Temps = append(f.Temps, ir.Byte, ir.Uint)
		f.Code = slices.Insert(f.Code, len(f.Code)-1,
			ir.Inst{Op: ir.OpConst, Dst: zero},
			ir.Inst{Op: ir.OpAddr, X: zero, Dst: zero + 1, Name: obj.Members[0]})
		p.Funcs[j] = f
	}
	if err := p.Verify(); err != nil {
		t.Fatal(err)
	}
	if b, ok := scalarBounds(p)[name]; ok {
		t.Errorf("inferred bound %d for aliased member", b)
	}
	if _, borrowed := borrowInputs(p); borrowed["take"][0] {
		t.Error("borrowed aliased member as immutable input")
	}
	if got := pointerSpaces(p, Map{})["main"][pc]; got != anySpace {
		t.Errorf("narrowed aliased cursor to %#x", got)
	}
}

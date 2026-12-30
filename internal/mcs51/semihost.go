package mcs51

import (
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
)

//go:embed runtime/semihost.c
var semihostRuntime []byte

func (o Options) semihostUnit() (ir.Unit, error) {
	if !strings.HasPrefix(o.Target.Name, "efm8") || !o.Target.CIP51() {
		return ir.Unit{}, fmt.Errorf("-semihosting requires an EFM8 target")
	}
	if o.Semihosting < 1 || o.Semihosting > 127 {
		return ir.Unit{}, fmt.Errorf("-semihosting-buffer requires 1..127 bytes")
	}
	return o.runtimeUnit("<semihosting>", semihostRuntime, fmt.Sprintf("CAPACITY=%d", o.Semihosting))
}

func semihostFunction(f ir.Func, name string) bool {
	return f.File == "<semihosting>" && (f.Name == name || strings.HasPrefix(f.Name, name+"."))
}

// Static storage normally survives removal of unreachable functions. The
// compiler-owned buffer has no other observers when the provider is unused.
func pruneSemihost(p *ir.Program) {
	if slices.ContainsFunc(p.Funcs, func(f ir.Func) bool { return semihostFunction(f, "__c2_putchar") }) {
		return
	}
	for j, f := range p.Funcs {
		if semihostFunction(f, "__c2_flush") {
			p.Funcs[j].Code = []ir.Inst{{Op: ir.OpRet, X: -1}}
			p.Funcs[j].Temps = nil
		}
	}
	p.Funcs = slices.DeleteFunc(p.Funcs, func(f ir.Func) bool { return semihostFunction(f, "__c2_trap") })
	p.Globals = slices.DeleteFunc(p.Globals, func(g ir.Global) bool { return g.Name == "__c2_output" })
	p.Objects = slices.DeleteFunc(p.Objects, func(o ir.Object) bool { return o.Name == "__c2_output" })
	delete(p.RAMRegions, "__c2_output")
}

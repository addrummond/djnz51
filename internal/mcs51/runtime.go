package mcs51

import (
	"github.com/addrummond/djnz51/internal/cpp"
	"github.com/addrummond/djnz51/internal/ir"
)

// Compiler-supplied providers get their own macro environment. Record
// expanded code for listings under the same name used by the linker.
func (o Options) runtimeUnit(name string, source []byte, defines ...string) (ir.Unit, error) {
	data, err := cpp.ProcessSource(name, source, defines, nil)
	if err != nil {
		return ir.Unit{}, err
	}
	unit := ir.Unit{Name: name, Source: data}
	o.Listing.generated(unit)
	return unit, nil
}

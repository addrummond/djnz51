// Package peripheral supplies the precompiled peripheral modules.
package peripheral

import (
	_ "embed"

	"github.com/addrummond/djnz51/internal/target"
)

//go:generate go run ./gen
//go:generate tinygo build -target=wasm-unknown -gc=conservative -tags=sb1 -no-debug -panic=trap -opt=2 -o sb1.wasm ./guest
//go:generate tinygo build -target=wasm-unknown -gc=conservative -tags=bb3 -no-debug -panic=trap -opt=2 -o bb3.wasm ./guest
//go:generate tinygo build -target=wasm-unknown -gc=leaking -no-debug -panic=trap -opt=2 -o testdata/mailbox.wasm ./testdata/mailbox

//go:embed sb1.wasm
var sb1 []byte

//go:embed bb3.wasm
var bb3 []byte

func Default(t target.Profile) []byte {
	switch {
	case t.EFM8SB1():
		return sb1
	case t.Name == "efm8bb31f64g":
		return bb3
	}
	return nil
}

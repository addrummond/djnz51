// Package assets provides the same compressed CPU reactor to both hosts.
package assets

import _ "embed"

//go:embed sim.wasm.gz
var CPU []byte

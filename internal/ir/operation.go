package ir

import "fmt"

// Operation identifies one three-address instruction. Numeric values
// stay local to the compiler. Text encoding keeps persisted IR readable.
type Operation uint8

const (
	OpInvalid Operation = iota
	OpConst
	OpLoad
	OpStore
	OpAddr
	OpIndLoad
	OpIndStore
	OpALoad
	OpAStore
	OpConv
	OpParam
	OpLookup
	OpShl
	OpShr
	OpAdd
	OpSub
	OpAnd
	OpOr
	OpXor
	OpMul
	OpDiv
	OpMod
	OpEq
	OpNe
	OpLt
	OpLe
	OpGt
	OpGe
	OpCall
	OpRet
	OpJz
	OpRequire
	OpMetadata
	OpAsm
	OpAsmOut
	OpNop
	OpJmp
)

var operationNames = [...]string{
	OpConst:    "const",
	OpLoad:     "load",
	OpStore:    "store",
	OpAddr:     "addr",
	OpIndLoad:  "indload",
	OpIndStore: "indstore",
	OpALoad:    "aload",
	OpAStore:   "astore",
	OpConv:     "conv",
	OpParam:    "param",
	OpLookup:   "lookup",
	OpShl:      "shl",
	OpShr:      "shr",
	OpAdd:      "add",
	OpSub:      "sub",
	OpAnd:      "and",
	OpOr:       "or",
	OpXor:      "xor",
	OpMul:      "mul",
	OpDiv:      "div",
	OpMod:      "mod",
	OpEq:       "eq",
	OpNe:       "ne",
	OpLt:       "lt",
	OpLe:       "le",
	OpGt:       "gt",
	OpGe:       "ge",
	OpCall:     "call",
	OpRet:      "ret",
	OpJz:       "jz",
	OpRequire:  "require",
	OpMetadata: "metadata",
	OpAsm:      "asm",
	OpAsmOut:   "asmout",
	OpNop:      "nop",
	OpJmp:      "jmp",
}

func (o Operation) String() string {
	if int(o) >= len(operationNames) {
		return "invalid"
	}
	return operationNames[o]
}
func (o Operation) MarshalText() ([]byte, error) {
	if int(o) >= len(operationNames) {
		return nil, fmt.Errorf("unknown IR operation %d", o)
	}
	return []byte(o.String()), nil
}

var operationByName = func() map[string]Operation {
	m := make(map[string]Operation, len(operationNames))
	for i, name := range operationNames {
		m[name] = Operation(i)
	}
	return m
}()

func (o *Operation) UnmarshalText(b []byte) error {
	v, ok := operationByName[string(b)]
	if !ok {
		return fmt.Errorf("unknown IR operation %q", b)
	}
	*o = v
	return nil
}

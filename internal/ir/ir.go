// Package ir translates a freestanding C subset to typed three-address code.
package ir

import "github.com/addrummond/djnz51/internal/asm51"

// Allow 127 source parameters plus a variadic block, result address and dispatch selector.
const maxNamedParams = 127
const MaxParams = maxNamedParams + 3

type Type uint8

const (
	Void      Type = iota
	Byte           // unsigned char
	Sbyte          // signed char
	Int            // signed 16-bit
	Uint           // unsigned 16-bit
	Int24          // signed 24-bit
	Uint24         // unsigned 24-bit
	Long           // signed 32-bit
	Ulong          // unsigned 32-bit
	Uint48         // internal storage and arithmetic for double
	LongLong       // signed 64-bit
	UlongLong      // unsigned 64-bit
	Float24
	Float
	Double
	LongDouble
)

// IsByte reports storage width. Only Byte zero-extends on promotion.
func (t Type) IsByte() bool { return t == Byte || t == Sbyte }

// Width returns the number of bytes in the target representation.
func (t Type) Width() int {
	switch t {
	case Byte, Sbyte, boolPointee:
		return 1
	case Int, Uint:
		return 2
	case Int24, Uint24, Float24:
		return 3
	case Long, Ulong, Float:
		return 4
	case Uint48, Double, LongDouble:
		return 6
	case LongLong, UlongLong:
		return 8
	default:
		return 0
	}
}

func (t Type) Signed() bool {
	return t == Sbyte || t == Int || t == Int24 || t == Long || t == LongLong
}

type Global struct {
	Name     string
	Type     Type
	Volatile bool
}

type Unit struct {
	Name   string
	Source []byte
}

type Table struct {
	Name string
	Data []byte
}

// Object groups storage for a global or automatic aggregate. Struct fields
// occupy consecutive bytes in declaration order. Union members all begin
// at offset zero. An array uses one name and occupies Size bytes.
type Object struct {
	Variadic    bool   `json:",omitempty"` // Compiler-owned argument pack.
	RecordTypes []Type // Allowed access widths and signedness for an array of structs.
	Name        string
	Members     []string
	Size        int
	Array       bool
	Union       bool
}

// UnusedFunction retains only the source extent of an unreachable definition.
type UnusedFunction struct {
	File, Name string
	Line, End  int
}

// XDataLayout describes additional requirements on an XDATA object.
// Fixed distinguishes a required address of zero from automatic placement.
type XDataLayout struct {
	Address, Alignment int
	Fixed              bool
}

type CodeRange struct{ Address, Size int }

type Program struct {
	accessTypes   map[evalCell]typedObject
	Warnings      []string `json:"-"`
	initializers  map[evalCell]*MetadataSource
	Metadata      []MetadataFact   `json:",omitempty"`
	SourceLines   []int            `json:"-"`
	StateValues   map[string][]int `json:",omitempty"` // Stored byte indexes the original integer values.
	RuntimeSource *Unit            `json:"-"`          // Generated C for source listings.

	LoopTraces       []LoopTrace   `json:"-"`
	Listing          bool          `json:"-"`
	SlotFolds        []SlotFold    `json:"-"`
	RemovedTests     []RemovedTest `json:"-"`
	Unreachable      []int         `json:"-"` // Stable references unreachable in every evaluated copy.
	xdataBytes       int
	hasCycles        bool
	hasRealVarargs   bool
	recursionStack   int
	FarPointers      bool                   `json:",omitempty"`
	FixedCode        map[string]CodeRange   `json:",omitempty"`
	constants        map[string]Type        // Static, read-only definitions pending whole-program placement.
	TracedLoops      bool                   `json:",omitempty"` // The candidate includes expanded loops.
	DirectLimit      int                    `json:"-"`          // Optional placement budget for the evaluated variant.
	Required         bool                   `json:",omitempty"` // An unresolved requirement excludes the original variant.
	MainMapping      []int                  `json:",omitempty"` // Original main PC to evaluated PC.
	Contributors     map[int][]int          `json:",omitempty"` // Operation source ID to folded call sites.
	XDataLayout      map[string]XDataLayout `json:",omitempty"`
	RAMRegions       map[string]string      `json:",omitempty"` // Explicit constraints keyed by linked object name.
	ImplicitVolatile map[string]bool        `json:",omitempty"` // Accesses preserved for interrupt sharing, without an explicit C qualifier.
	Unused           []UnusedFunction       `json:"-"`
	Registers        map[string]Register
	Addresses        []AddressInit     `json:",omitempty"`
	Initial          map[string][]byte // Nonzero global initializers by object name, low byte first.
	tls              map[string]map[string]string
	ThreadRoots      []string
	SwapThreadFrames bool `json:",omitempty"` // Backend-only overlay of private thread call graphs.
	TickHandler      string
	FastSwitch       bool `json:",omitempty"`
	Quantum, TickHz  int
	Interrupts       map[int]string // Vector number to handler name.
	IRQPriorities    map[int]int    `json:",omitempty"` // Missing vectors have priority zero.
	FirmwareIRQs     bool           // Firmware configures and acknowledges its own interrupts.
	Objects          []Object
	Bools            map[string]bool
	Tables           []Table
	Globals          []Global
	Funcs            []Func
}

func (p *Program) pointerType() Type {
	if p != nil && p.FarPointers {
		return Uint24
	}
	return Uint
}

// Argument preserves C order independently of the physical parameter
// slots. Specializing a pointer or binding a constant can remove a slot.
type Argument struct {
	Name, Base  string
	Slot        int
	Constant    bool
	FullPointer bool `json:",omitempty"` // Incoming address, including its memory space.
	Restricted  bool `json:",omitempty"` // Outermost pointer qualifier on the definition.
	Value       uint64
}

type Func struct {
	SharedFrame    bool `json:",omitempty"` // Backend-only, saved with each thread image.
	maxDepth       int
	Recursion      *RecursionLimit `json:",omitempty"`
	Arguments      []Argument      `json:",omitempty"`
	DefinitionLine int             `json:"-"` // Location metadata, independent of the linked code cache key.
	EndLine        int             `json:"-"` // Closing brace in the definition file.
	lineFiles      map[int]string  // Only for bodies spanning multiple presumed files.
	Objects        []Object
	Locals         []Global // Automatic scalars in declaration order with program-unique names.
	Inline         bool     `json:",omitempty"` // C inline specifier on the definition.
	Internal       bool
	Hot            int  // Active speed priority, zero for size.
	HotDisabled    bool `json:",omitempty"` // Preserve function boundaries for the -speed=0 profile image.
	AccessWeight   int  `json:",omitempty"` // Candidate weight for memory and register allocation.
	File           string
	Params         []Type
	Name           string
	Ret            Type
	Temps          []Type
	Code           []Inst
}

// Hot functions keep the same call boundaries when collecting a profile.
func (f *Func) HasHotAttribute() bool { return f.Hot != 0 || f.HotDisabled }

// Inst indices refer to Func.Temps. Each temporary has one definition.
// A basic block begins at entry, at a branch target or after a terminator.
// jz branches to Target (an instruction index) or falls through. jmp and ret
// have no fallthrough. Void calls have Dst -1 and void returns have X -1.
//
// const assigns Value, load and store access Name, conv converts X to Dst's
// type. add/sub/mul and eq/ne/lt/le/gt/ge take same-type promoted X and Y.
// div/mod require the same promoted type for both operands.
// and/or/xor take same-type promoted operands. shl/shr promote each operand
// independently. lookup reads a CODE value from Name at byte offset X. param
// reads the parameter at position Value. Comparisons return Int. call
// invokes Name with Args in order. store, jz and ret consume X. aload
// loads one array element at byte offset X. astore writes X at byte offset Y.
// addr materializes Name + byte offset X as a stored pointer. indload
// reads through X and indstore writes X through Y. For compact RAM
// addresses, Name identifies a target on the inferred page.
// require consumes X as a compile-time condition and has no destination.
// metadata consumes group, item and value in Args with a literal label.
type Inst struct {
	access       *typedAccess
	Optimization *Optimization `json:"-"`
	Region       *SpeedRegion  `json:",omitempty"`
	Op           Operation
	VAArg        bool          `json:",omitempty"` // Load through a variadic cursor.
	realVAArg    bool          // Fetch of a promoted floating-point variadic argument.
	Volatile     bool          `json:",omitempty"` // Qualification of an access through a pointer.
	IntToPtr     bool          `json:",omitempty"` // Conversion from integer to pointer breaks address provenance.
	WideIndex    bool          `json:",omitempty"` // Indexed access or address may use a second offset byte.
	FastMultiply bool          `json:",omitempty"` // Use byte products for a wide multiply.
	FastShift    bool          `json:",omitempty"` // Use the faster shift sequence.
	DepthLimit   bool          `json:",omitempty"` // Constant used by the recursive depth guard.
	CaseFirst    bool          `json:",omitempty"` // Switch entry jump over the case bodies to the tests.
	Atomic       *AtomicAccess `json:",omitempty"`
	Trips        int           `json:",omitempty"` // Proven trip count on a loop back edge for costing.
	*InstExtra
	Origin    string   // Source file when different from the function's file.
	Bases     []string // Call-site array names for pointer arguments.
	Args      []int
	Dst, X, Y int
	Name      string
	Value     uint64
	Target    int
	Line      int
}

// InstExtra holds immutable payloads for uncommon instructions. Embedding
// keeps their fields flat in the serialized IR. Replace the entire payload
// when rewriting an instruction shared by optimization candidates.
type InstExtra struct {
	Block      *asm51.Block   `json:"Assembly,omitempty"`
	Metadata   *MetadataLabel `json:"Label,omitempty"`
	Message    string         `json:"AssertionMessage,omitempty"`
	TrapReason string         `json:"Trap,omitempty"`
}

func (i *Inst) Assembly() *asm51.Block {
	if i.InstExtra == nil {
		return nil
	}
	return i.Block
}

func (i *Inst) Label() *MetadataLabel {
	if i.InstExtra == nil {
		return nil
	}
	return i.Metadata
}

func (i *Inst) AssertionMessage() string {
	if i.InstExtra == nil {
		return ""
	}
	return i.Message
}

func (i *Inst) Trap() string {
	if i.InstExtra == nil {
		return ""
	}
	return i.TrapReason
}

// A known-base pointer can be consumed directly by an indexed access
// without ever materializing its address in an OpAddr instruction.
func (i Inst) addressBases(yield func(string) bool) {
	switch i.Op {
	case OpAddr, OpALoad, OpAStore:
		yield(i.Name)
	case OpCall:
		for _, base := range i.Bases {
			if base != "" && !yield(base) {
				return
			}
		}
	}
}

// Calls without specialized pointers need no base metadata. Hidden
// arguments and calls synthesized during lowering have no base either.
func (i Inst) baseAt(k int) string {
	if k >= len(i.Bases) {
		return ""
	}
	return i.Bases[k]
}

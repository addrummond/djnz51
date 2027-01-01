package mcs51

// opcode identifies an instruction form before final branch relaxation.
// Its numeric value is local to a compiler build. Listings use the mnemonic.
type opcode uint8

const (
	opNone opcode = iota
	pageSpan
	opADD
	opADDC
	opADDCI
	opADDCR
	opADDI
	opADDR
	opANL
	opANLDI
	opANLI
	opANLR
	opCALL
	opCJNE
	opCJNEA
	opCJNER
	opCLR
	opCLR_A
	opCLRBIT
	opCPL_A
	opCPLBIT
	opCPLC
	opDB
	opDEC
	opDECA
	opDECR
	opDIVAB
	opDJNZ
	opDJNZR0
	opINC
	opINCA
	opINCDPTR
	opINCR
	opINLINE
	opJB
	opJBC
	opJC
	opJMP
	opJMPAtAPlusDPTR
	opJNB
	opJNC
	opJNZ
	opJZ
	opLCALL
	opLJMP
	opMOVAtR0A
	opMOVAtR0D
	opMOVAtR0I
	opMOVAAtR0
	opMOVAD
	opMOVAI
	opMOVAR
	opMOVBITC
	opMOVC
	opMOVCBIT
	opMOVDAtR0
	opMOVDA
	opMOVDD
	opMOVDI
	opMOVDPTR
	opMOVDR
	opMOVR0A
	opMOVR6A
	opMOVRA
	opMOVRD
	opMOVRI
	opMOVXAtR0A
	opMOVXAtDPTRA
	opMOVXAAtDPTR
	opMULAB
	opNOP
	opORL
	opORLDI
	opORLI
	opORLR
	opPOP
	opPUSH
	opRET
	opRETI
	opRL_A
	opRR_A
	opSWAP_A
	opRLC
	opRRC
	opSETBIT
	opSJMP
	opSUBB
	opSUBBI
	opSUBBR
	opXCHAtR0
	opXCHR6
	opXRL
	opXRLDI
	opXRLI
	opXRLR
	opMOVAtR1D
)

type encodingForm uint8

const (
	specialForm encodingForm = iota
	implied
	registerForm
	byteForm
)

type instructionInfo struct {
	name                string
	width               uint8
	carry               carryEffect
	direct              uint8 // Leading operands naming direct addresses or registers.
	form                encodingForm
	bits                byte
	register, immediate opcode
}

// Width is the shortest form. Branch expansion and variable-length
// inline assembly are handled by node.width.
var instructions = [...]instructionInfo{
	pageSpan:         {name: "@page-span"},
	opADD:            {name: "ADD", width: 2, carry: defineCarry, direct: 1, bits: 0x25, register: opADDR, immediate: opADDI},
	opADDC:           {name: "ADDC", width: 2, carry: readCarry, direct: 1, bits: 0x35, register: opADDCR, immediate: opADDCI},
	opADDCI:          {name: "ADDCI", width: 2, carry: readCarry, form: byteForm, bits: 0x34},
	opADDCR:          {name: "ADDCR", width: 1, carry: readCarry, direct: 1, form: registerForm, bits: 0x38},
	opADDI:           {name: "ADDI", width: 2, carry: defineCarry, form: byteForm, bits: 0x24},
	opADDR:           {name: "ADDR", width: 1, carry: defineCarry, direct: 1, form: registerForm, bits: 0x28},
	opANL:            {name: "ANL", width: 2, carry: keepCarry, direct: 1, form: byteForm, bits: 0x55, register: opANLR, immediate: opANLI},
	opANLDI:          {name: "ANLDI", width: 3, carry: keepCarry, bits: 0x53},
	opANLI:           {name: "ANLI", width: 2, carry: keepCarry, form: byteForm, bits: 0x54},
	opANLR:           {name: "ANLR", width: 1, carry: keepCarry, direct: 1, form: registerForm, bits: 0x58},
	opCALL:           {name: "CALL", width: 2, carry: defineCarry},
	opCJNE:           {name: "CJNE", width: 3, carry: defineCarry},
	opCJNEA:          {name: "CJNEA", width: 3, carry: defineCarry},
	opCJNER:          {name: "CJNER", width: 3, carry: defineCarry},
	opCLR:            {name: "CLR", width: 1, carry: defineCarry},
	opCLR_A:          {name: "CLR A", width: 1, carry: keepCarry},
	opCLRBIT:         {name: "CLRBIT", width: 2, carry: keepCarry, form: byteForm, bits: 0xc2},
	opCPL_A:          {name: "CPL A", width: 1, carry: keepCarry, form: implied, bits: 0xf4},
	opCPLBIT:         {name: "CPLBIT", width: 2, carry: keepCarry, form: byteForm, bits: 0xb2},
	opCPLC:           {name: "CPLC", width: 1, carry: readCarry, form: implied, bits: 0xb3},
	opDB:             {name: "DB", width: 1, carry: barrierCarry, form: byteForm},
	opDEC:            {name: "DEC", width: 2, carry: keepCarry, direct: 1, register: opDECR},
	opDECA:           {name: "DECA", width: 1, carry: keepCarry, form: implied, bits: 0x14},
	opDECR:           {name: "DECR", width: 1, carry: keepCarry, direct: 1, form: registerForm, bits: 0x18},
	opDIVAB:          {name: "DIVAB", width: 1, carry: defineCarry, form: implied, bits: 0x84},
	opDJNZ:           {name: "DJNZ", width: 3, carry: branchCarry, direct: 1},
	opDJNZR0:         {name: "DJNZR0", width: 2, carry: branchCarry},
	opINC:            {name: "INC", width: 2, carry: keepCarry, direct: 1, register: opINCR},
	opINCA:           {name: "INCA", width: 1, carry: keepCarry, form: implied, bits: 0x04},
	opINCDPTR:        {name: "INCDPTR", width: 1, carry: keepCarry, form: implied, bits: 0xa3},
	opINCR:           {name: "INCR", width: 1, carry: keepCarry, direct: 1, form: registerForm, bits: 0x08},
	opINLINE:         {name: "INLINE", width: 0, carry: barrierCarry},
	opJB:             {name: "JB", width: 3, carry: branchCarry, bits: 0x20},
	opJBC:            {name: "JBC", width: 3, carry: branchCarry},
	opJC:             {name: "JC", width: 2, carry: readCarry, bits: 0x40},
	opJMP:            {name: "JMP", width: 2, carry: branchCarry},
	opJMPAtAPlusDPTR: {name: "JMP@A+DPTR", width: 1, carry: barrierCarry, form: implied, bits: 0x73},
	opJNB:            {name: "JNB", width: 3, carry: branchCarry, bits: 0x30},
	opJNC:            {name: "JNC", width: 2, carry: readCarry, bits: 0x50},
	opJNZ:            {name: "JNZ", width: 2, carry: branchCarry, bits: 0x70},
	opJZ:             {name: "JZ", width: 2, carry: branchCarry, bits: 0x60},
	opLCALL:          {name: "LCALL", width: 3, carry: defineCarry},
	opLJMP:           {name: "LJMP", width: 3, carry: branchCarry},
	opMOVAtR0A:       {name: "MOV@R0A", width: 1, carry: keepCarry},
	opMOVAtR1D:       {name: "MOV@R1D", width: 2, carry: keepCarry, direct: 1, form: byteForm, bits: 0xa7},
	opMOVAtR0D:       {name: "MOV@R0D", width: 2, carry: keepCarry, direct: 1, form: byteForm, bits: 0xa6},
	opMOVAtR0I:       {name: "MOV@R0I", width: 2, carry: keepCarry, form: byteForm, bits: 0x76},
	opMOVAAtR0:       {name: "MOVA@R0", width: 1, carry: keepCarry, form: implied, bits: 0xe6},
	opMOVAD:          {name: "MOVAD", width: 2, carry: keepCarry, direct: 1},
	opMOVAI:          {name: "MOVAI", width: 2, carry: keepCarry},
	opMOVAR:          {name: "MOVAR", width: 1, carry: keepCarry, direct: 1},
	opMOVBITC:        {name: "MOVBITC", width: 2, carry: readCarry, form: byteForm, bits: 0x92},
	opMOVC:           {name: "MOVC", width: 1, carry: keepCarry, form: implied, bits: 0x93},
	opMOVCBIT:        {name: "MOVCBIT", width: 2, carry: defineCarry, form: byteForm, bits: 0xa2},
	opMOVDAtR0:       {name: "MOVD@R0", width: 2, carry: keepCarry, direct: 1, form: byteForm, bits: 0x86},
	opMOVDA:          {name: "MOVDA", width: 2, carry: keepCarry, direct: 1},
	opMOVDD:          {name: "MOVDD", width: 3, carry: keepCarry, direct: 2},
	opMOVDI:          {name: "MOVDI", width: 3, carry: keepCarry, direct: 1, bits: 0x75},
	opMOVDPTR:        {name: "MOVDPTR", width: 3, carry: keepCarry},
	opMOVDR:          {name: "MOVDR", width: 2, carry: keepCarry, direct: 2},
	opMOVR0A:         {name: "MOVR0A", width: 1, carry: keepCarry, form: implied, bits: 0xf8},
	opMOVR6A:         {name: "MOVR6A", width: 1, carry: keepCarry, form: implied, bits: 0xfe},
	opMOVRA:          {name: "MOVRA", width: 1, carry: keepCarry, direct: 1},
	opMOVRD:          {name: "MOVRD", width: 2, carry: keepCarry, direct: 2},
	opMOVRI:          {name: "MOVRI", width: 2, carry: keepCarry, direct: 1},
	opMOVXAtR0A:      {name: "MOVX@R0A", width: 1, carry: keepCarry, form: implied, bits: 0xf2},
	opMOVXAtDPTRA:    {name: "MOVX@DPTRA", width: 1, carry: keepCarry, form: implied, bits: 0xf0},
	opMOVXAAtDPTR:    {name: "MOVXA@DPTR", width: 1, carry: keepCarry, form: implied, bits: 0xe0},
	opMULAB:          {name: "MULAB", width: 1, carry: defineCarry, form: implied, bits: 0xa4},
	opNOP:            {name: "NOP", width: 1, carry: keepCarry, form: implied, bits: 0x00},
	opORL:            {name: "ORL", width: 2, carry: keepCarry, direct: 1, bits: 0x45, register: opORLR, immediate: opORLI},
	opORLDI:          {name: "ORLDI", width: 3, carry: keepCarry, bits: 0x43},
	opORLI:           {name: "ORLI", width: 2, carry: keepCarry, form: byteForm, bits: 0x44},
	opORLR:           {name: "ORLR", width: 1, carry: keepCarry, direct: 1, form: registerForm, bits: 0x48},
	opPOP:            {name: "POP", width: 2, carry: barrierCarry, form: byteForm, bits: 0xd0},
	opPUSH:           {name: "PUSH", width: 2, carry: barrierCarry, form: byteForm, bits: 0xc0},
	opRET:            {name: "RET", width: 1, carry: defineCarry},
	opRETI:           {name: "RETI", width: 1, carry: defineCarry, form: implied, bits: 0x32},
	opRL_A:           {name: "RL A", width: 1, carry: keepCarry, form: implied, bits: 0x23},
	opRR_A:           {name: "RR A", width: 1, carry: keepCarry, form: implied, bits: 0x03},
	opSWAP_A:         {name: "SWAP A", width: 1, carry: keepCarry, form: implied, bits: 0xc4},
	opRLC:            {name: "RLC", width: 1, carry: readCarry, form: implied, bits: 0x33},
	opRRC:            {name: "RRC", width: 1, carry: readCarry, form: implied, bits: 0x13},
	opSETBIT:         {name: "SETBIT", width: 2, carry: keepCarry, form: byteForm, bits: 0xd2},
	opSJMP:           {name: "SJMP", width: 2, carry: branchCarry},
	opSUBB:           {name: "SUBB", width: 2, carry: readCarry, direct: 1, bits: 0x95, register: opSUBBR, immediate: opSUBBI},
	opSUBBI:          {name: "SUBBI", width: 2, carry: readCarry, form: byteForm, bits: 0x94},
	opSUBBR:          {name: "SUBBR", width: 1, carry: readCarry, direct: 1, form: registerForm, bits: 0x98},
	opXCHAtR0:        {name: "XCH@R0", width: 1, carry: keepCarry, form: implied, bits: 0xc6},
	opXCHR6:          {name: "XCHR6", width: 1, carry: keepCarry, form: implied, bits: 0xce},
	opXRL:            {name: "XRL", width: 2, carry: keepCarry, direct: 1, bits: 0x65, register: opXRLR, immediate: opXRLI},
	opXRLDI:          {name: "XRLDI", width: 3, carry: keepCarry, bits: 0x63},
	opXRLI:           {name: "XRLI", width: 2, carry: keepCarry},
	opXRLR:           {name: "XRLR", width: 1, carry: keepCarry, direct: 1, form: registerForm, bits: 0x68},
}

func (op opcode) String() string { return instructions[op].name }

var opcodeByName = func() map[string]opcode {
	m := make(map[string]opcode, len(instructions))
	for i, info := range instructions {
		if i > int(pageSpan) && opcode(i) != opINLINE {
			m[info.name] = opcode(i)
		}
	}
	return m
}()

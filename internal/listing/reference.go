package listing

// The reference describes the forms emitted by djnz51. Operand values and
// control-flow destinations come from the final image in the listing.
type explanation struct{ Summary, Detail string }

const (
	stackCall = "The CPU pushes the following instruction's address onto the internal stack, low byte first. SP increases by two. RET uses that address to resume execution."
	relative  = "The last byte is a signed displacement from the end of this instruction, with a range of −128 to +127 bytes."
	addFlags  = "A keeps the low eight bits. C records unsigned carry, AC records carry out of bit 3, and OV records signed overflow."
	logic     = "The first operand receives the result. A direct port destination reads the output latch."
)

var reference = map[string]explanation{
	"ACALL": {"Call a subroutine in the next PC's 2 KiB page.", "The target combines 11 encoded bits with the top five bits of the following address. " + stackCall},
	"LCALL": {"Call a subroutine at a 16-bit code address.", "The two bytes after the opcode give the destination, high byte first. " + stackCall},
	"RET":   {"Return to the instruction after a call.", "Pop the high byte of the saved PC, then the low byte. SP decreases by two. The caller and callee arrange any register restoration separately."},
	"RETI":  {"Return from an interrupt and release its priority level.", "Pop the high and low bytes of the interrupted PC and decrease SP by two. The interrupt controller ends the current service level. Software must restore any saved registers and status flags."},
	"AJMP":  {"Jump within the next PC's 2 KiB page.", "Combine the five high bits of the following address with the 11 target bits in this instruction. The stack stays unchanged."},
	"LJMP":  {"Jump to a 16-bit code address.", "Load the PC from the next two bytes in high-to-low order. Execution continues there without pushing a return address."},
	"SJMP":  {"Jump by a signed byte offset.", relative + " The jump always executes and leaves the stack unchanged."},
	"JMP":   {"Jump to the code address DPTR + A.", "Add the unsigned accumulator to the 16-bit data pointer, wrapping at 65536, and load the sum into the PC. Both registers retain their values. Jump tables use this to select an entry."},
	"JBC":   {"Clear a set bit and branch.", "If the bit is set, clear it and take the branch in the same instruction. A clear bit falls through unchanged. " + relative},
	"JB":    {"Branch if the addressed bit is set.", "Read the selected bit without clearing it. A zero bit falls through. " + relative},
	"JNB":   {"Branch if the addressed bit is clear.", "Read the selected bit without changing it. A set bit falls through. " + relative},
	"JC":    {"Branch if carry is set.", "Test C in the program status word. C keeps its value. " + relative},
	"JNC":   {"Branch if carry is clear.", "Test C in the program status word. C keeps its value. " + relative},
	"JZ":    {"Branch if the accumulator is zero.", "Test all eight bits of A directly. A keeps its value. " + relative},
	"JNZ":   {"Branch if the accumulator is nonzero.", "Test all eight bits of A directly. Any set bit takes the branch. A keeps its value. " + relative},
	"CJNE":  {"Branch on inequality and set carry for unsigned less-than.", "Compare the first two operands without modifying them. C becomes 1 if the first is smaller, otherwise 0. Equal operands fall through. " + relative},
	"DJNZ":  {"Decrement the counter and branch if the result is nonzero.", "Subtract one modulo 256 before testing. An initial zero wraps to 255 and takes the branch. Carry stays unchanged. " + relative},
	"ADD":   {"Add the source to A.", "Add the second operand to the accumulator, ignoring incoming carry. " + addFlags},
	"ADDC":  {"Add the source and incoming carry to A.", "Include C as one extra unit to propagate carry from a lower byte. " + addFlags},
	"SUBB":  {"Subtract the source and incoming borrow from A.", "Compute A minus the second operand minus C, keeping the low byte. C reports an unsigned borrow, AC a borrow across the low nibble, and OV signed overflow. Clear C before an independent subtraction."},
	"INC":   {"Increase the operand by one.", "Wrap at 256 for a byte or 65536 for DPTR. The increment generates no carry, so a multi-byte increment needs a separate test for wraparound."},
	"DEC":   {"Decrease the byte by one.", "Write the result back to the operand. Zero becomes 255. The decrement generates no borrow in C."},
	"MUL":   {"Multiply unsigned A and B into a 16-bit product.", "A receives the low byte and B the high byte. C clears. OV is set exactly when the product exceeds 255."},
	"DIV":   {"Divide unsigned A by B, leaving the remainder in B.", "A receives the integer quotient and B the remainder. C clears. A zero divisor sets OV and leaves both results undefined. Otherwise OV clears."},
	"RL":    {"Rotate A left one bit.", "Bit 7 wraps to bit 0. Carry stays unchanged."},
	"RR":    {"Rotate A right one bit.", "Bit 0 wraps to bit 7. Carry stays unchanged."},
	"SWAP":  {"Exchange the two nibbles of A.", "Bits 7 through 4 exchange places with bits 3 through 0. Carry stays unchanged."},
	"DA":    {"Adjust A after packed BCD addition.", "Add 6 if the low nibble exceeds 9 or AC is set. Then add 0x60 if the high nibble exceeds 9 or carry is set. Carry indicates decimal overflow."},
	"XCHD":  {"Exchange the low nibbles of A and internal RAM.", "R0 or R1 points to the RAM byte. Both high nibbles stay unchanged."},
	"RLC":   {"Rotate A left by one bit through carry.", "Bit 7 moves into C, each lower bit moves up one place, and the old C enters bit 0. This forms a nine-bit rotation."},
	"RRC":   {"Rotate A right by one bit through carry.", "Bit 0 moves into C, each higher bit moves down one place, and the old C enters bit 7. This forms a nine-bit rotation."},
	"ANL":   {"Keep bits set in both operands.", "Each zero in the second operand clears the corresponding bit. " + logic},
	"ORL":   {"Set bits present in either operand.", "Each one in the second operand sets the corresponding bit. " + logic},
	"XRL":   {"Toggle the bits selected by the second operand.", "Each one in the second operand inverts the corresponding bit. " + logic},
	"CLR":   {"Write zero to the selected operand.", "CLR A clears all eight accumulator bits. CLR C clears carry. A bit address selects a single bit and leaves its neighbours intact."},
	"CPL":   {"Complement the selected operand.", "CPL A inverts all eight bits of A and preserves carry. CPL C flips carry. CPL bit toggles a bit in place and leaves carry alone unless the target is carry itself."},
	"SETB":  {"Set the addressed bit to one.", "Write a one to the selected bit of bit-addressable RAM or a peripheral register. Other bits in the byte are preserved."},
	"MOV":   {"Copy the second operand into the first.", "The destination selects the width. A carry transfer moves one bit, a DPTR immediate moves 16 bits, and ordinary transfers move a byte. In direct-to-direct MOV the encoding places the source address before the destination."},
	"MOVC":  {"Read a byte from code memory into A.", "Use the original unsigned A as an offset from DPTR or the address of the following instruction for @A+PC. The sum wraps at 65536. The fetched byte replaces A and DPTR keeps its value."},
	"MOVX":  {"Transfer a byte between A and external data memory.", "DPTR supplies a 16-bit address, or R0 or R1 supplies the low byte with P2 as the high byte. A as the first operand means a read. A as the second means a write. DPTR stays unchanged."},
	"XCH":   {"Exchange A with the other operand.", "Save the original values, then write each byte into the other's location. Both operands change together without using a stack slot."},
	"PUSH":  {"Save a byte on the internal stack.", "Increment SP, then copy the directly addressed byte to internal RAM at the new SP. The stack grows toward higher addresses."},
	"POP":   {"Restore a byte from the internal stack.", "Read internal RAM at SP, decrement SP and write the saved byte to the direct destination. Popping into SP itself replaces the decremented pointer."},
	"NOP":   {"Advance to the next instruction.", "Consume one instruction byte without changing the data registers or flags. Elapsed time depends on the processor core."},
}

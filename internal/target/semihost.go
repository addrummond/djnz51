package target

// Semihosting describes the linked mailbox and its single hardware breakpoint.
type Semihosting struct {
	Breakpoint, Length, Buffer, Capacity int
	Space                                string
	SHA256                               string
}

// Valid checks the linked trap and the entire mailbox before either
// debugger reads target memory. The trap is a single NOP.
func (h *Semihosting) Valid(dev Profile, op byte, loaded bool) bool {
	return h != nil && dev.CIP51() && h.Breakpoint > 0 && h.Breakpoint < dev.FlashBytes && loaded && op == 0 &&
		h.Space == "IDATA" && h.Length >= 128 && h.Length <= 254 && h.Buffer == h.Length+1 &&
		h.Capacity >= 1 && h.Capacity <= 256-h.Buffer
}

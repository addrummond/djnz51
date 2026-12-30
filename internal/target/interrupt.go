package target

// InterruptRegister describes a priority or enable SFR or the page
// selector used to access it. All enable and priority bits and SFRPAGE
// reset to zero.
type InterruptRegister struct {
	Name    string
	Address int
	Pages   []byte // nil for a common SFR
}

// InterruptRegisters uses the device's aliases so writes to unrelated
// peripherals at the same direct address don't change priority facts.
func (p Profile) InterruptRegisters() []InterruptRegister {
	regs := []InterruptRegister{{"IE", 0xa8, nil}, {"IP", 0xb8, nil}}
	for _, r := range p.Registers() {
		switch r.Name {
		case "SFRPAGE", "IPH", "EIE1", "EIP1", "EIP1H", "EIE2", "EIP2", "EIP2H":
		default:
			continue
		}
		if r.Page == "all" {
			regs = append(regs, InterruptRegister{r.Name, int(r.Address), nil})
			continue
		}
		// Paged interrupt controls are on pages 00 and 10.
		page := byte(0)
		if r.Page == "10" {
			page = 0x10
		}
		n := len(regs) - 1
		if regs[n].Name != r.Name {
			regs = append(regs, InterruptRegister{r.Name, int(r.Address), nil})
			n++
		}
		regs[n].Pages = append(regs[n].Pages, page)
	}
	return regs
}

// InterruptBit identifies the enable register, low priority register and
// shared bit index. Vector holes still occupy bits. On four-level parts
// the high priority register has the same name with an H suffix.
func InterruptBit(vector int) (enable, priority string, bit int) {
	switch {
	case vector >= 15:
		return "EIE2", "EIP2", vector - 15
	case vector >= 7:
		return "EIE1", "EIP1", vector - 7
	default:
		return "IE", "IP", vector
	}
}

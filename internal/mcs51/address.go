package mcs51

import "github.com/addrummond/djnz51/internal/place"

// Small targets use two tag pages. With up to 32 KiB of CODE,
// bit 15 marks a RAM pointer and 0xff still identifies internal RAM.
// Far pointers keep a full DPTR address and a separate tag byte.
const (
	internalPage = 0xff
	externalPage = 0xfe
)

func (a *Asm) ramBase(loc place.Location) int {
	tag := ramPage(loc.Space)
	if a.far {
		return tag<<16 | loc.Address
	}
	if a.extended && tag == externalPage {
		return 0x8000 + loc.Address
	}
	return tag<<8 | loc.Address
}

// Add a byte displacement to the placed address, carrying into DPH.
func address(a *Asm, loc place.Location, name string, d, x int, literals []byte, wide bool) {
	if loc.Space == place.Unspecified {
		a.jump(opMOVDPTR, name)
		if x >= literalBase && literals[x-literalBase] == 0 && (!wide || literals[x-literalBase+1] == 0) {
			a.emit(opMOVDD, d, 0x82)
			a.emit(opMOVDD, d+1, 0x83)
		} else {
			if x >= literalBase {
				a.emit(opMOVAI, int(literals[x-literalBase]))
			} else {
				a.emit(opMOVAD, x)
			}
			a.emit(opADD, 0x82)
			a.emit(opMOVDA, d)
			if wide && x >= literalBase {
				a.emit(opMOVAI, int(literals[x+1-literalBase]))
			} else if wide {
				a.emit(opMOVAD, x+1)
			} else {
				a.emit(opCLR_A)
			}
			a.emit(opADDC, 0x83)
			a.emit(opMOVDA, d+1)
		}
		if a.far {
			a.emit(opMOVDI, d+2, 0)
		}
		return
	}
	base := a.ramBase(loc)
	if x >= literalBase {
		base += int(literals[x-literalBase])
		if wide {
			base += int(literals[x-literalBase+1]) << 8
		}
		a.emit(opMOVDI, d, base&255)
		a.emit(opMOVDI, d+1, base>>8&255)
	} else {
		a.emit(opMOVAD, x)
		a.emit(opADDI, base&255)
		a.emit(opMOVDA, d)
		if a.extended && loc.Space == place.XDATA {
			if wide {
				a.emit(opMOVAD, x+1)
			} else {
				a.emit(opCLR_A)
			}
			a.emit(opADDCI, base>>8&255)
			a.emit(opMOVDA, d+1)
		} else {
			a.emit(opMOVDI, d+1, base>>8&255)
		}
	}
	if a.far {
		a.emit(opMOVDI, d+2, base>>16)
	}
}

func indirect(a *Asm, here string, ptr, value, n int, store bool, spaces spaceMask, page int, literals []byte) {
	// A one-byte XDATA cursor has a known DPH from final placement.
	fixedPage := spaces == externalSpace
	spaces &= anySpace
	tag := 1
	if a.far {
		tag = 2
	}
	// A literal full pointer includes its tag. Compact pointers have
	// only an offset, so their space still comes from placement.
	if ptr >= literalBase && literals != nil {
		lo := ptr - literalBase
		page := int(literals[lo+tag])
		if a.extended && !a.far && page >= 128 && page != internalPage {
			page = externalPage
		}
		switch page {
		case internalPage:
			spaces = internalSpace
		case externalPage:
			spaces = externalSpace
		default:
			if !store {
				spaces = codeSpace
			}
		}
	}
	if store {
		spaces &^= codeSpace
	}
	if spaces == 0 {
		spaces = internalSpace | externalSpace
		if !store {
			spaces |= codeSpace
		}
	}
	// Dispatch once per object. Loads leave their final byte in A for
	// the common write below, except when R0 is the only possible path.
	dptr := func(code bool) {
		for k := range n {
			if k != 0 {
				a.emit(opINCDPTR)
			}
			if store {
				a.emit(opMOVAD, value+k)
				a.emit(opMOVXAtDPTRA)
				continue
			}
			if code {
				a.emit(opCLR_A)
				a.emit(opMOVC)
			} else {
				a.emit(opMOVXAAtDPTR)
			}
			if k+1 < n {
				a.emit(opMOVDA, value+k)
			}
		}
	}
	internal, done := here+".internal", here+".accessed"
	if ptr >= literalBase && literals != nil && (spaces == codeSpace || spaces == externalSpace) {
		lo := ptr - literalBase
		address := int(literals[lo])
		if spaces == codeSpace {
			address |= int(literals[lo+1]) << 8
		} else if a.extended {
			hi := int(literals[lo+1])
			if !a.far {
				hi &= 127
			}
			address |= hi << 8
		}
		a.emit(opMOVDPTR, address)
		dptr(spaces == codeSpace)
	} else if a.extended && !fixedPage && spaces != internalSpace {
		if spaces&internalSpace != 0 {
			a.emit(opMOVAD, ptr+tag)
			a.emit(opINCA)
			a.jump(opJZ, internal)
		}
		a.emit(opMOVDD, 0x82, ptr)
		if spaces&codeSpace != 0 {
			if spaces&externalSpace != 0 {
				a.emit(opMOVAD, ptr+tag)
				a.jump(opJB, here+".external", 0xe7)
			}
			a.emit(opMOVDD, 0x83, ptr+1)
			dptr(true)
		}
		if spaces&externalSpace != 0 {
			if spaces&codeSpace != 0 {
				a.jump(opSJMP, done)
				a.Label(here + ".external")
			}
			if a.far {
				a.emit(opMOVDD, 0x83, ptr+1)
			} else {
				a.emit(opMOVAD, ptr+1)
				a.emit(opANLI, 127)
				a.emit(opMOVDA, 0x83)
			}
			dptr(false)
		}
		if spaces&internalSpace != 0 {
			a.jump(opSJMP, done)
			a.Label(internal)
		}
	} else if spaces != internalSpace {
		if spaces&internalSpace != 0 {
			a.emit(opMOVAD, ptr+1)
			a.emit(opINCA)
			a.jump(opJZ, internal)
		}
		a.emit(opMOVDD, 0x82, ptr)
		if spaces&codeSpace != 0 {
			if spaces&externalSpace != 0 {
				if spaces&internalSpace == 0 {
					a.emit(opMOVAD, ptr+1)
					a.emit(opINCA)
				}
				a.emit(opINCA)
				a.jump(opJZ, here+".external")
			}
			a.emit(opMOVDD, 0x83, ptr+1)
			dptr(true)
		}
		if spaces&externalSpace != 0 {
			if spaces&codeSpace != 0 {
				a.jump(opSJMP, done)
				a.Label(here + ".external")
				a.emit(opMOVDA, 0x83)
			} else {
				a.emit(opMOVDI, 0x83, page)
			}
			dptr(false)
		}
		if spaces&internalSpace != 0 {
			a.jump(opSJMP, done)
			a.Label(internal)
		}
	}
	if spaces&internalSpace != 0 {
		a.emit(opMOVRD, 0, ptr)
		for k := range n {
			if k != 0 {
				a.emit(opINC, 0)
			}
			switch {
			case store && value >= literalBase:
				a.emit(opMOVAD, value+k)
				a.emit(opMOVAtR0A)
			case store:
				a.emit(opMOVAtR0D, value+k)
			case spaces == internalSpace || k+1 < n:
				a.emit(opMOVDAtR0, value+k)
			default:
				a.emit(opMOVAAtR0)
			}
		}
		if !store && spaces == internalSpace {
			return
		}
	}
	a.Label(done)
	if !store {
		a.emit(opMOVDA, value+n-1)
	}
}

package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/place"
)

// Only capture addresses that are final at selection time.
func selectCopies(f ir.Func, loc map[string]place.Location) map[int]selection {
	var copies map[int]selection
	for _, c := range f.ByteCopies() {
		src, dst := loc[c.Src], loc[c.Dst]
		if src.Space != place.XDATA || dst.Space != place.XDATA {
			continue
		}
		if copies == nil {
			copies = map[int]selection{}
		}
		copies[c.Start] = selection{c.End, func(a *Asm, _ map[string]int, label func(int) string) {
			a.copyXData(label(c.Start)+".copy", src.Address+c.Offset, dst.Address+c.Offset, c.Count)
		}}
	}
	return copies
}

func (a *Asm) copyXData(loop string, x, y, n int) {
	if a.sb1 {
		// SB1 implements an unpaged MOVX @Ri. Classic uses P2 and
		// larger EFM8s use EMI0CN, which belong to the firmware.
		a.emit(opMOVDPTR, x)
		a.emit(opMOVRI, 0, y)
		a.emit(opMOVRI, 1, n&255)
		a.Label(loop)
		a.emit(opMOVXAAtDPTR)
		a.emit(opMOVXAtR0A)
		a.emit(opINCDPTR)
		a.emit(opINCR, 0)
		a.jump(opDJNZ, loop, 1)
		return
	}
	// A common low byte lets both streams share DPTR, even across
	// page boundaries when the same XOR exchanges every page pair.
	mask := x ^ y
	aligned := mask&255 == 0
	for k := 256 - x%256; aligned && k < n; k += 256 {
		aligned = (x+k)^(y+k) == mask
	}
	if !aligned && x>>8 == (x+n-1)>>8 && y>>8 == (y+n-1)>>8 {
		// Independent low bytes, each confined to its original page.
		a.emit(opMOVRI, 0, x&255)
		a.emit(opMOVRI, 1, y&255)
		a.emit(opMOVDI, 0xf0, n&255)
		if x>>8 == y>>8 {
			a.emit(opMOVDI, 0x83, x>>8)
		}
		a.Label(loop)
		if x>>8 != y>>8 {
			a.emit(opMOVDI, 0x83, x>>8)
		}
		a.emit(opMOVDR, 0x82, 0)
		a.emit(opMOVXAAtDPTR)
		if x>>8 != y>>8 {
			a.emit(opMOVDI, 0x83, y>>8)
		}
		a.emit(opMOVDR, 0x82, 1)
		a.emit(opMOVXAtDPTRA)
		a.emit(opINCR, 0)
		a.emit(opINCR, 1)
		a.jump(opDJNZ, loop, 0xf0)
		return
	}
	// Count the partial group first. After reaching zero R1 wraps
	// naturally for each remaining group of 256 bytes.
	a.emit(opMOVDPTR, x)
	a.emit(opMOVRI, 1, n&255)
	if n > 256 {
		a.emit(opMOVRI, 0, (n+255)/256)
	}
	a.Label(loop)
	a.emit(opMOVXAAtDPTR)
	if aligned {
		if mask != 0 {
			a.emit(opXRLDI, 0x83, mask>>8)
		}
		a.emit(opMOVXAtDPTRA)
		if mask != 0 {
			a.emit(opXRLDI, 0x83, mask>>8)
		}
		a.emit(opINCDPTR)
	} else {
		// Uneven page crossings require carry propagation. Advance by
		// the fixed displacement to the destination, then to the next source.
		a.emit(opMOVDA, 0xf0)
		a.offsetDPTR(y - x)
		a.emit(opMOVAD, 0xf0)
		a.emit(opMOVXAtDPTRA)
		a.offsetDPTR(x - y + 1)
	}
	a.jump(opDJNZ, loop, 1)
	if n > 256 {
		a.jump(opDJNZ, loop, 0)
	}
}

func (a *Asm) offsetDPTR(delta int) {
	a.emit(opMOVAD, 0x82)
	a.emit(opADDI, delta&255)
	a.emit(opMOVDA, 0x82)
	a.emit(opMOVAD, 0x83)
	a.emit(opADDCI, (delta>>8)&255)
	a.emit(opMOVDA, 0x83)
}

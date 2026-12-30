// Package layout extracts the register data needed for simulation.
package layout

import (
	"github.com/addrummond/djnz51/internal/device"
	"github.com/addrummond/djnz51/internal/peripheral/registers"
	"github.com/addrummond/djnz51/internal/target"
)

func For(t target.Profile) registers.Layout {
	var l registers.Layout
	if t.EFM8SB1() {
		l.Selector = device.SFRPage
		l.Timer2 = true
		for i := range l.Banks[0] {
			if !device.Common[128+i] {
				l.Banks[0][i] = 1
			}
		}
		for _, r := range device.Registers {
			switch r.Page {
			case "00", "all":
				l.Base[r.Address-128] = r.Reset
			case "0F":
				l.PageF[r.Address-128] = r.Reset
			}
		}
		return l
	}
	l.Base[1] = 7
	for i := 0; i <= 0x30; i += 16 {
		l.Base[i] = 255
	}
	if f := t.PagedFamily(); f != nil {
		l.Selector = device.SFRPage
		l.Control = f.PageControl
		l.XSelector = 0xe7
		l.XMask = byte((t.XDATABytes - 1) >> 8)
		l.Banks = f.Banks
		if f == device.UB2 {
			l.Selector = 0xbf
			l.XSelector = 0xaa
			for i, banked := range f.PageF {
				if banked {
					l.Banks[0][i] = 1
				}
			}
		}
	}
	return l
}

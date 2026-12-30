package debug51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestProfile(t *testing.T) {
	m := new(Machine)
	// MOV R0,#2 / DJNZ R0,self / LCALL 9 / SJMP self / RET
	copy(m.CPU.Code[:], []byte{0x78, 2, 0xd8, 0xfe, 0x12, 0, 9, 0x80, 0xfe, 0x22})
	for i := range 10 {
		m.Loaded[i] = true
	}
	m.Reset()
	m.Break[7] = true
	hit, err := m.Run(20, false)
	if err != nil || !hit || m.Instructions != 5 || m.CPU.Cycles != 9 || m.PeakSP != 9 || m.CPU.PC != 7 {
		t.Fatalf("hit %v, %v, %d instructions %d cycles peak %d PC %d", hit, err, m.Instructions, m.CPU.Cycles, m.PeakSP, m.CPU.PC)
	}
	if e := m.Profile[2]; e == nil || e.Hits != 2 || e.Cycles != 4 || e.Next[2] != 1 || e.Next[4] != 1 {
		t.Fatal(e)
	}
	if hit, err = m.Run(5, true); err != nil || !hit || m.Instructions != 6 {
		t.Fatal(hit, err, m.Instructions)
	}
	m.CPU.XRAM[0x500] = 12
	m.Reset()
	if m.Instructions != 0 || m.CPU.XRAM[0x500] != 0 || len(m.Profile) != 0 || !m.Break[7] {
		t.Fatal("reset")
	}
	m.Loaded[2] = false
	if hit, err = m.Run(5, false); hit || err != ErrUnmapped || m.Instructions != 1 {
		t.Fatal(hit, err, m.Instructions)
	}
}

func TestInterruptCycles(t *testing.T) {
	m := new(Machine)
	m.Reset()
	m.Loaded[0], m.Loaded[11] = true, true
	m.CPU.SetDirect(0xa8, 0x82)
	m.CPU.SetDirect(0x88, 0x20)
	for i := 0; i < 4 && m.Interrupts == 0; i++ {
		m.Loaded[i] = true
		if err := m.Step(); err != nil {
			t.Fatal(err)
		}
	}
	if m.CPU.PC != 11 || m.Interrupts != 1 || m.InterruptCycles != 2 || m.CPU.Cycles != m.InterruptCycles+m.Instructions {
		t.Fatalf("PC %d, %d interrupts (%d cycles), %d instructions", m.CPU.PC, m.Interrupts, m.InterruptCycles, m.Instructions)
	}
}

func TestTrapResume(t *testing.T) {
	m := new(Machine)
	m.CPU.Target, _ = target.Parse("efm8lb1")
	m.Reset()
	m.Loaded[0], m.Loaded[1], m.Loaded[2] = true, true, true
	m.Break[1] = true
	h := &target.Semihosting{Breakpoint: 1, Space: "IDATA", Length: 128, Buffer: 129, Capacity: 2}
	if err := m.SetSemihosting(h); err != nil {
		t.Fatal(err)
	}
	copy(m.CPU.IRAM[128:], []byte{2, 'a', 'b'})
	var got []byte
	m.Output = func(s Source, b byte) { got = append(got, b) }
	if hit, err := m.Run(2, false); !hit || err != nil || len(got) != 0 {
		t.Fatal("break before trap", err)
	}
	if _, err := m.Run(2, true); err != nil || string(got) != "ab" || m.Instructions != 3 {
		t.Fatal("resume", got, err)
	}
	m.Reset()
	m.CPU.IRAM[128] = 3
	if _, err := m.Run(1, false); err != nil {
		t.Fatal(err)
	}
	if err := m.Step(); err == nil {
		t.Fatal("accepted oversized output")
	}
}

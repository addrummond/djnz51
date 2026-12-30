package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"github.com/addrummond/djnz51/internal/c2wire"
	"github.com/addrummond/djnz51/internal/picoprobe"
)

const (
	indirectRead = c2wire.IndirectRead
	sfrPage      = 0xa7
	debugPage    = 1
	xLow         = 0xad
	xHigh        = 0xc7
	xData        = 0x84
)

type CPURegisters struct {
	A, B, PSW, SP byte
	DPTR          uint16
	R             [8]byte
}

func (cpu debugCPU) read(cmd, addr byte, dst []byte) error {
	if link, ok := cpu.Registers.(*picoLink); ok {
		return link.readDebug(cmd, addr, dst)
	}
	return cpu.ReadDebug(cpu.transfer, cmd, addr, dst)
}

func (cpu debugCPU) get(addr byte) (byte, error) {
	var b [1]byte
	err := cpu.read(directRead, addr, b[:])
	return b[0], err
}

func (cpu debugCPU) put(addr, v byte) error {
	if link, ok := cpu.Registers.(*picoLink); ok {
		_, err := link.request(picoprobe.DebugWrite, []byte{addr, v})
		return err
	}
	if err := cpu.writeSFR(cpu.transfer, addr, v); err != nil {
		return fmt.Errorf("write debug register %#x: %w", addr, err)
	}
	got, err := cpu.get(addr)
	if err != nil {
		return err
	}
	if got != v {
		return fmt.Errorf("debug register %#x read %#x, expected %#x", addr, got, v)
	}
	return nil
}

// SFRPAGE belongs to the program. Restore it before stepping or running.
func (cpu debugCPU) onPage(page byte, run func() error) (err error) {
	old, err := cpu.get(sfrPage)
	if err != nil {
		return err
	}
	if old == page {
		return run()
	}
	defer func() {
		if e := cpu.put(sfrPage, old); e != nil {
			err = errors.Join(err, fmt.Errorf("restore SFRPAGE: %w", e))
		}
	}()
	if err = cpu.put(sfrPage, page); err != nil {
		return err
	}
	return run()
}

func (s *DebugSession) checkMemory(o DebugOptions) error {
	// The BB31F64G derivative is checked at attach.
	if s.bb3 {
		return nil
	}
	cpu := s.cpu
	return cpu.onPage(15, func() error {
		id, err := cpu.get(0xe3)
		if err != nil {
			return err
		}
		if o.XRAM.Start+o.XRAM.Count > 256 {
			return fmt.Errorf("SB1 XRAM range exceeds 0xff")
		}
		size := capacity(id)
		if size == 0 {
			return fmt.Errorf("unknown EFM8SB1 derivative %#x", id)
		}
		if o.XRAM.Count > 0 && size == 2048 {
			return fmt.Errorf("2 KB EFM8SB1 has no XRAM")
		}
		for _, b := range o.Breakpoints {
			if int(b) >= size {
				return fmt.Errorf("breakpoint %#x outside %d-byte flash", b, size)
			}
		}
		return nil
	})
}

// The debug monitor saves A, PSW, bank zero R0–R2 and DPTR at
// direct addresses 0x22–0x28. Its scratch values can appear in indirect RAM.
func (cpu debugCPU) iram(ctx context.Context, start int, dst []byte) error {
	for len(dst) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(len(dst), 32)
		cmd, addr := byte(indirectRead), byte(start)
		if start < 3 {
			cmd, addr = directRead, 0x24+byte(start)
			n = min(n, 3-start)
		}
		if err := cpu.read(cmd, addr, dst[:n]); err != nil {
			return err
		}
		start += n
		dst = dst[n:]
	}
	return nil
}

func (cpu debugCPU) registers(ctx context.Context) (*CPURegisters, error) {
	var saved [7]byte
	if err := cpu.read(directRead, 0x22, saved[:]); err != nil {
		return nil, err
	}
	r := &CPURegisters{A: saved[0], PSW: saved[1], DPTR: binary.LittleEndian.Uint16(saved[5:])}
	var err error
	if r.SP, err = cpu.get(0x81); err != nil {
		return nil, err
	}
	if r.B, err = cpu.get(0xf0); err != nil {
		return nil, err
	}
	bank := int(r.PSW & 0x18)
	dst := r.R[:]
	if bank == 0 {
		copy(dst, saved[2:5])
		dst = dst[3:]
		bank = 3
	}
	if err = cpu.iram(ctx, bank, dst); err != nil {
		return nil, err
	}
	return r, nil
}

func (cpu debugCPU) xram(ctx context.Context, start int, dst []byte) error {
	return cpu.onPage(debugPage, func() (err error) {
		lo, err := cpu.get(xLow)
		if err != nil {
			return err
		}
		hi, err := cpu.get(xHigh)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, cpu.put(xLow, lo), cpu.put(xHigh, hi)) }()
		if err = cpu.put(xLow, byte(start)); err != nil {
			return err
		}
		if err = cpu.put(xHigh, byte(start>>8)); err != nil {
			return err
		}
		// Reading the debug data port advances its address, not the SFR number.
		for i := range dst {
			if err = ctx.Err(); err != nil {
				return err
			}
			if dst[i], err = cpu.get(xData); err != nil {
				return err
			}
		}
		return nil
	})
}

func (cpu debugCPU) inspect(ctx context.Context, o DebugOptions, result *DebugResult) error {
	if o.Registers {
		r, err := cpu.registers(ctx)
		if err != nil {
			return fmt.Errorf("read registers: %w", err)
		}
		result.Registers = r
	}
	if o.IRAM.Count > 0 {
		buf := make([]byte, o.IRAM.Count)
		if err := cpu.iram(ctx, o.IRAM.Start, buf); err != nil {
			return fmt.Errorf("read IRAM: %w", err)
		}
		result.IRAM = buf
	}
	if o.XRAM.Count > 0 {
		buf := make([]byte, o.XRAM.Count)
		if err := cpu.xram(ctx, o.XRAM.Start, buf); err != nil {
			return fmt.Errorf("read XRAM: %w", err)
		}
		result.XRAM = buf
	}
	return ctx.Err()
}

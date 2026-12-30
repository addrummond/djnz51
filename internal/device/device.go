// Package device describes peripheral registers independently of compiler bindings.
package device

import (
	"math/bits"
	"strings"
)

//go:generate go run ./gen

type Register struct {
	Name         string
	Address      byte
	Page         string // "all", "00", "0F", or "rtc" for indirect RTC registers
	Reset, Known byte
	Fields       []Field
}

type Field struct {
	Name   string
	Mask   byte
	Access string
	Values []Value
}

type Value struct {
	Name string
	Code int // unshifted
}

type Vector struct {
	Name   string
	Number int
}

func (f Field) Shift() int { return bits.TrailingZeros8(f.Mask) }
func (r Register) ReadOnly() bool {
	for _, f := range r.Fields {
		if strings.Contains(f.Access, "W") {
			return false
		}
	}
	return len(r.Fields) > 0
}

func (r Register) BitName(f Field) string {
	if r.Page == "rtc" || r.Address%8 != 0 || bits.OnesCount8(f.Mask) != 1 {
		return ""
	}
	if r.Name == "P0" || r.Name == "P1" || r.Name == "P2" || r.Name == "P3" {
		return r.Name + "_" + strings.TrimPrefix(f.Name, "B")
	}
	return r.Name + "_" + f.Name
}

// SFRPage selects one of the two direct register banks on the EFM8SB1.
const SFRPage = 0xa7

var Common [256]bool

func init() {
	for _, r := range Registers {
		if r.Page == "all" {
			Common[r.Address] = true
		}
	}
}

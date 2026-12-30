package place

import "fmt"

// Space identifies an allocated memory region. Keep lexical order for
// packing ties. The solver's preference order is separate.
type Space uint8

const (
	Unspecified Space = iota
	BIT
	DATA
	IDATA
	SBIT
	SFR
	XDATA
)

var spaceNames = [...]string{BIT: "BIT", DATA: "DATA", IDATA: "IDATA", SBIT: "SBIT", SFR: "SFR", XDATA: "XDATA"}

func (s Space) IsBit() bool { return s == BIT || s == SBIT }
func (s Space) String() string {
	if int(s) >= len(spaceNames) {
		return "unknown"
	}
	return spaceNames[s]
}

func ParseSpace(name string) (Space, bool) {
	for i, n := range spaceNames {
		if name == n {
			return Space(i), true
		}
	}
	return Unspecified, false
}

func (s Space) MarshalText() ([]byte, error) {
	if int(s) >= len(spaceNames) {
		return nil, fmt.Errorf("invalid memory space %d", s)
	}
	return []byte(s.String()), nil
}
func (s *Space) UnmarshalText(b []byte) error {
	v, ok := ParseSpace(string(b))
	if !ok {
		return fmt.Errorf("unknown memory space %q", b)
	}
	*s = v
	return nil
}

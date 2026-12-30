// Package picoprobe defines the USB CDC protocol shared by djnz51 and TinyGo.
// Each request and response fits in one full-speed USB packet. The host
// allows one outstanding request and never retries a failed write.
package picoprobe

const (
	Hello byte = iota
	Frame
	Send
	Receive
	Reset
	UART
	Start
	Drain
	Stop
	Stats
	Check
	Tune
	Begin
	Boot
	End
	KeepAlive
	DebugRead
	DebugWrite
	DebugStep
	Control
	Halt
	Disturb
	CaptureC2D
	BootC2D
)
const (
	Failed byte = 1 + iota
	Stopped
	Interrupted
)

const (
	Version    = "djnz51-pico/9"
	UARTHeader = 5 // little-endian baud and discard flag, followed by optional TX bytes
	Max        = 56
	magic      = 0xd5
)

type Packet struct {
	Seq, Code byte
	Data      [Max]byte
	N         int
}

func crc(b []byte) uint16 {
	c := uint16(0xffff)
	for _, v := range b {
		c ^= uint16(v) << 8
		for range 8 {
			if c&0x8000 != 0 {
				c = c<<1 ^ 0x1021
			} else {
				c <<= 1
			}
		}
	}
	return c
}

type Buffer [Max + 6]byte

func (p *Packet) Encode(b *Buffer) []byte {
	b[0], b[1], b[2], b[3] = magic, p.Seq, p.Code, byte(p.N)
	n := 4 + copy(b[4:], p.Data[:p.N])
	c := crc(b[:n])
	b[n], b[n+1] = byte(c), byte(c>>8)
	return b[:n+2]
}

type Decoder struct {
	b Buffer
	n int
}

func (d *Decoder) Push(v byte, p *Packet) bool {
	if d.n == 0 && v != magic {
		return false
	}
	d.b[d.n] = v
	d.n++
	if d.n < 4 {
		return false
	}
	n := int(d.b[3])
	if n > Max {
		d.n = 0
		return false
	}
	if d.n < n+6 {
		return false
	}
	d.n = 0
	if crc(d.b[:4+n]) != uint16(d.b[4+n])|uint16(d.b[5+n])<<8 {
		return false
	}
	p.Seq, p.Code, p.N = d.b[1], d.b[2], n
	copy(p.Data[:], d.b[4:4+n])
	return true
}

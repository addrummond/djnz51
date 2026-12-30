//go:build tinygo && pico2

// Command djnz51-pico bridges USB CDC to C2 and the target's UART.
package main

import (
	"machine"
	"time"

	"github.com/addrummond/djnz51/internal/picoprobe"
)

const (
	ck   = machine.GP2
	data = machine.GP3
)

type console struct{ baud uint32 }

func (c *console) Exchange(baud uint32, discard bool, tx, rx []byte) (int, error) {
	u := machine.UART0
	if baud != c.baud {
		if err := u.Configure(machine.UARTConfig{TX: machine.NoPin, RX: machine.GP1, BaudRate: baud}); err != nil {
			return 0, err
		}
		c.baud = baud
	}
	if discard {
		for range u.Buffered() {
			u.ReadByte()
		}
		return 0, nil
	}
	// UART0.Write waits for the last stop bit. Release GP0 between
	// packets so even a disconnected client cannot leave TX driving.
	if len(tx) != 0 {
		machine.GP0.Configure(machine.PinConfig{Mode: machine.PinUART})
		// Establish idle high before the first start bit on a floating RX.
		time.Sleep(time.Second / time.Duration(baud))
		_, err := u.Write(tx)
		machine.GP0.Configure(machine.PinConfig{Mode: machine.PinInputPullup})
		if err != nil {
			return 0, err
		}
	}
	n := min(len(rx), u.Buffered())
	for i := range n {
		rx[i], _ = u.ReadByte()
	}
	return n, nil
}

var server picoprobe.Server

func main() {
	server.Bus.Engine = initEngine()
	server.UART = &console{}
	server.Capture = &capture{}
	var decoder picoprobe.Decoder
	var req, res picoprobe.Packet
	var buf picoprobe.Buffer
	var last time.Time
	for {
		if machine.Serial.Buffered() == 0 {
			if !server.Poll() {
				time.Sleep(50 * time.Microsecond)
			}
			continue
		}
		now := time.Now()
		if now.Sub(last) > 100*time.Millisecond {
			decoder = picoprobe.Decoder{}
		}
		last = now
		v, _ := machine.Serial.ReadByte()
		if decoder.Push(v, &req) {
			server.Handle(&req, &res)
			machine.Serial.Write(res.Encode(&buf))
		}
	}
}

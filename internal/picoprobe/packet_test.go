package picoprobe

import (
	"bytes"
	"testing"
)

func TestPacket(t *testing.T) {
	if crc([]byte("123456789")) != 0x29b1 {
		t.Fatal("CRC-16/CCITT-FALSE check failed")
	}
	var dec Decoder
	for n := 0; n <= Max; n++ {
		p := Packet{Seq: magic, Code: Send, N: n}
		for i := range n {
			p.Data[i] = byte(i) ^ magic
		}
		var b Buffer
		frame := p.Encode(&b)
		broken := bytes.Clone(frame)
		broken[len(broken)-1] ^= 1
		var got Packet
		for _, v := range append([]byte{0, magic, 1, 2, Max + 1}, broken...) {
			if dec.Push(v, &got) {
				t.Fatal("accepted invalid request")
			}
		}
		for i, v := range frame {
			if dec.Push(v, &got) != (i == len(frame)-1) {
				t.Fatalf("length %d, byte %d", n, i)
			}
		}
		if got != p {
			t.Fatalf("got %+v want %+v", got, p)
		}
	}
}

func TestInvalidRequests(t *testing.T) {
	var s Server // no pins: malformed requests must not touch hardware
	for _, req := range []Packet{
		{Code: Frame, N: 2, Data: [Max]byte{4}},
		{Code: Reset, N: 1},
		{Code: Receive, N: 1, Data: [Max]byte{Max + 1}},
		{Code: Send},
		{Code: Start, N: 4, Data: [Max]byte{1, 0, 254, 2}},
		{Code: Start, N: 4, Data: [Max]byte{1, 0, 127, 1}},
		{Code: Start, N: 4, Data: [Max]byte{1, 0, 128, 128}},
		{Code: UART, N: 5},
		{Code: UART, N: 6, Data: [Max]byte{0x80, 0x25, 0, 0, 1, 42}},
		{Code: UART, N: 5, Data: [Max]byte{0x80, 0x25, 0, 0, 2}},
	} {
		req.Seq = 42
		var res Packet
		s.Handle(&req, &res)
		if res.Seq != 42 || res.Code != Failed {
			t.Fatalf("accepted %+v", req)
		}
	}
}

package probe

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

type tracePins struct {
	level  byte
	trace  string
	reply  string
	fail   int
	resets int
}

func (p *tracePins) Reset() error { p.resets++; return nil }
func (p *tracePins) Pulse() error {
	p.trace += string(p.level)
	if len(p.trace) == p.fail {
		return errors.New("clock failed")
	}
	return nil
}
func (p *tracePins) Drive(high bool) error {
	p.level = '0'
	if high {
		p.level = '1'
	}
	return nil
}
func (p *tracePins) Release() error { p.level = 'Z'; return nil }
func (p *tracePins) Sample() (bool, error) {
	if p.level != 'Z' || len(p.reply) == 0 {
		return false, errors.New("unexpected sample")
	}
	b := p.reply[0]
	p.reply = p.reply[1:]
	return b == '1', nil
}
func TestWireFrames(t *testing.T) {
	// Z means the host has released C2D at that clock edge.
	for _, tc := range []struct {
		name, reply, trace string
		want               byte
	}{
		{"address", "", "Z11" + "10000101" + "Z", 0},
		{"status", "10100100", "Z01" + "ZZZZZZZZ" + "Z", 0x25},
		{"write", "001", "Z10" + "00" + "10000101" + "ZZZ" + "Z", 0},
		{"read", "01" + "10000101", "Z00" + "00" + "ZZ" + "ZZZZZZZZ" + "Z", 0xa1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &tracePins{level: 'Z', reply: tc.reply}
			w := newWire(p)
			var got byte
			var err error
			switch tc.name {
			case "address":
				err = w.Address(0xa1)
			case "status":
				got, err = w.Status()
			case "write":
				err = w.WriteData(0xa1)
			case "read":
				got, err = w.ReadData()
			}
			if err != nil || got != tc.want || p.trace != tc.trace || p.reply != "" || p.level != 'Z' {
				t.Fatalf("got %#x, trace %q, unconsumed %q, error %v", got, p.trace, p.reply, err)
			}
		})
	}
}

func TestWireFailureReleasesData(t *testing.T) {
	p := &tracePins{level: 'Z', fail: 5}
	if err := newWire(p).Address(0x25); err == nil || p.level != 'Z' || len(p.trace) != 5 {
		t.Fatal(err, p)
	}
}

func TestWireStableIdentity(t *testing.T) {
	const good = "110100100" + "101000000" // ID 0x25, revision 2, each preceded by ready
	const stale = "111111110" + "101000000"
	for _, tc := range []struct {
		reply     string
		wantCalls int
	}{{good + good, 1}, {stale + good + good, 1}, {good + stale + good, 0}} {
		p := &tracePins{level: 'Z', reply: tc.reply}
		calls := 0
		stop := errors.New("operation failed")
		err := newWire(p).connect(func(_ c2Port, id Identification) error {
			calls++
			if id.DeviceID != 0x25 || id.Revision != 2 {
				t.Fatalf("unexpected identity %+v", id)
			}
			return stop
		})
		if calls != tc.wantCalls || err == nil || errors.Is(err, stop) != (calls == 1) || p.reply != "" || p.resets != 0 {
			t.Fatalf("calls=%d remaining=%q resets=%d err=%v", calls, p.reply, p.resets, err)
		}
	}
}

func TestWireResetAfterInterruption(t *testing.T) {
	for _, fail := range []int{1, 5, 12, 13, 20, 28, 35} {
		p := &tracePins{level: 'Z', fail: fail, reply: "11"}
		w := newWire(p)
		err := newPort(w).restart()
		if err == nil || p.resets != 1 || len(p.trace) != fail || p.level != 'Z' {
			t.Fatalf("fail=%d pins=%+v err=%v", fail, p, err)
		}
	}
	p := &tracePins{level: 'Z', fail: 4}
	w := newWire(p)
	if _, err := w.ReadData(); err == nil {
		t.Fatal("expected interruption")
	}
	if err := newPort(w).restart(); err != nil || p.resets != 1 || len(p.trace) != 4 {
		t.Fatal(p, err)
	}
}

func TestPollWire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct {
			gap   time.Duration
			ready int
			want  string
		}{
			{80 * time.Millisecond, 3, ""},
			{time.Millisecond, 0, "wiring"},
			{320 * time.Millisecond, 0, "host load"},
		} {
			n := 0
			err := c2wire.Poll("WAIT", "wiring", func() (bool, error) { time.Sleep(tc.gap); n++; return n == tc.ready, nil })
			if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("%+v: %v", tc, err)
			}
		}
	})
}

func TestPhysicalTargetReset(t *testing.T) {
	const pair = "110100100" + "101000000"
	badPulse := errors.New("failed pulse")
	for _, tc := range []struct {
		name, reply string
		pulseErr    error
		want        string
	}{
		{"identified", pair + pair, nil, ""},
		{"one reply", pair, nil, "reset sent"},
		{"pulse error", pair + pair, badPulse, "failed pulse"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &tracePins{level: 'Z', reply: tc.reply}
			id, err := resetTarget(newWire(p), func() error {
				if p.trace != "" || p.resets != 0 {
					t.Fatal("unexpected traffic before reset")
				}
				p.resets++
				return tc.pulseErr
			})
			if p.resets != 1 {
				t.Fatal("reset count", p.resets)
			}
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("got %v, expected %q", err, tc.want)
				}
				if tc.pulseErr != nil && (p.trace != "" || !errors.Is(err, tc.pulseErr)) {
					t.Fatal("continued after failed reset", p.trace, err)
				}
				return
			}
			if err != nil || id.DeviceID != 0x25 || id.Revision != 2 || p.reply != "" {
				t.Fatal(id, err, p.reply)
			}
		})
	}
	if _, err := (Device{}).ResetTarget(); err == nil {
		t.Fatal("accepted USB adapter")
	}
}

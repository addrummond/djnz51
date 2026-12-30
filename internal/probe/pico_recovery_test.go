package probe

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/addrummond/djnz51/internal/picoprobe"
)

type leaseMonitor struct {
	monitor
	revision byte
}

func (m *leaseMonitor) Frame(op, v byte) (byte, error) {
	switch op {
	case 0:
		switch m.addr {
		case 0:
			return 0x25, nil
		case 1:
			return m.revision, nil
		}
		return m.ReadData()
	case 1:
		return 0, m.WriteData(v)
	case 2:
		return m.Status()
	case 3:
		return 0, m.Address(v)
	}
	panic("invalid frame")
}
func (*leaseMonitor) Pulse() error { panic("unexpected clock pulse") }
func (*leaseMonitor) Reset() error { panic("unexpected reset") }

func TestPicoLease(t *testing.T) {
	for _, scenario := range []string{"idle", "hit", "replacement", "restore failure", "reconnect"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := &leaseMonitor{revision: 2}
				m.page = 15
				m.debug[0x85] = 42
				original := m.debug
				s := picoprobe.Server{Bus: picoprobe.Bus{Engine: m}}
				send := func(op byte, fail bool, data ...byte) {
					t.Helper()
					req := picoprobe.Packet{Code: op}
					req.N = copy(req.Data[:], data)
					var res picoprobe.Packet
					s.Handle(&req, &res)
					if (res.Code != 0) != fail {
						t.Fatalf("command %d returned %d %q", op, res.Code, res.Data[:res.N])
					}
				}
				send(picoprobe.Disturb, true, 1)
				send(picoprobe.Tune, true, 15, 4)
				send(picoprobe.Begin, false)
				send(picoprobe.DebugWrite, false, 0xa7, 1)
				send(picoprobe.DebugWrite, false, 0x85, 7)
				send(picoprobe.DebugWrite, false, 0x85, 8)
				send(picoprobe.DebugWrite, false, 0xf4, 1)
				time.Sleep(2 * time.Second)
				send(picoprobe.KeepAlive, false)
				time.Sleep(2 * time.Second)
				s.Poll()
				if m.ctl != 1 || m.page != 1 || m.debug[0x85] != 8 {
					t.Fatal("live session lost")
				}
				switch scenario {
				case "hit":
					send(picoprobe.Control, false, 0)
				case "replacement":
					m.revision++
				case "restore failure":
					m.fail = 0x85
				}
				if scenario != "reconnect" {
					time.Sleep(picoprobe.Lease + time.Millisecond)
					s.Poll()
					send(picoprobe.KeepAlive, true)
				}
				failed := scenario == "replacement" || scenario == "restore failure"
				send(picoprobe.Hello, failed)
				if failed {
					if m.ctl != 1 || m.debug[0x85] != 8 || s.Bus.Recoveries != 0 {
						t.Fatal("unsafe recovery")
					}
					return
				}
				if m.ctl != 0 || m.hit || m.page != 15 || m.debug != original || s.Bus.Recoveries != 1 {
					t.Fatal("session not restored")
				}
			})
		})
	}
}

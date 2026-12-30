package picoprobe

import (
	"bytes"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/addrummond/djnz51/internal/c2wire"
)

// Each entry is a register operation, including the value to return or
// the byte we expect the programmer to write.
type step struct{ op, value byte }
type script struct {
	t   *testing.T
	ops []step
}

func (s *script) next(op, v byte) byte {
	if len(s.ops) == 0 {
		s.t.Fatalf("unexpected C2 op %d", op)
	}
	a := s.ops[0]
	s.ops = s.ops[1:]
	if a.op != op || op&1 != 0 && a.value != v {
		s.t.Fatalf("got %d/%02x, want %+v", op, v, a)
	}
	return a.value
}
func (s *script) Address(v byte) error    { s.next(3, v); return nil }
func (s *script) WriteData(v byte) error  { s.next(1, v); return nil }
func (s *script) Status() (byte, error)   { return s.next(2, 0), nil }
func (s *script) ReadData() (byte, error) { return s.next(0, 0), nil }

func TestService(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, test := range []string{"line", "other", "bad length", "invalid status"} {
			s := &script{t: t}
			ctrl := func(v byte) { s.ops = append(s.ops, step{3, 2}, step{1, v}, step{3, 2}, step{0, v}) }
			read := func(cmd, addr byte, b ...byte) {
				s.ops = append(s.ops, step{3, 0xb4}, step{1, cmd}, step{2, 0}, step{2, 1}, step{0, 13}, step{1, addr}, step{2, 0}, step{1, byte(len(b))}, step{2, 0})
				for _, v := range b {
					s.ops = append(s.ops, step{2, 1}, step{0, v})
				}
			}
			if test == "invalid status" {
				s.ops = []step{{2, 255}}
			} else {
				// A transient indication alone must not latch FPCTL.
				s.ops = []step{{2, 4}, {2, 0}, {2, 4}, {2, 4}}
				ctrl(1)
				if test == "other" {
					read(9, 32, 0, 1)
				} else {
					read(9, 32, 0x34, 0x12)
					if test == "line" {
						read(11, 128, 2, 'A')
						read(11, 130, '\n')
						ctrl(0)
					} else {
						read(11, 128, 33, 'A')
					}
				}
			}
			var st stream
			st.start(0x1234, 128, 32)
			var err error
			for len(s.ops) > 0 && err == nil {
				err = st.poll(c2wire.Port{Registers: s}, func() error { return errInvalidStatus })
			}
			var r Packet
			st.read(true, &r)
			if len(s.ops) != 0 || (err != nil) != (test == "bad length" || test == "invalid status") || (r.Code == Stopped) != (test == "other") || test == "line" && !bytes.Equal(r.Data[:r.N], []byte("A\n")) {
				t.Fatalf("%s: %+v %v, %d steps remaining", test, r, err, len(s.ops))
			}
		}
	})
}

func TestRealign(t *testing.T) {
	for _, tc := range []struct {
		name   string
		ops    []step
		pulses int
		ok     bool
	}{
		{"shift", []step{{2, 255}, {2, 0}, {2, 4}, {2, 4}, {2, 4}, {3, 0}, {0, 0x25}, {3, 0}, {0, 0x25}}, 3, true},
		{"wrong device", []step{{2, 4}, {2, 4}, {3, 0}, {0, 0x28}}, 1, false},
		{"unstable", []step{{2, 0}, {2, 0}, {3, 0}, {0, 0x25}, {3, 0}, {0, 0xff}}, 1, false},
		{"disconnected", bytesToStatus(bytes.Repeat([]byte{255}, 12)), 12, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &script{t, tc.ops}
			pulses := 0
			err := realign(c2wire.Port{Registers: s}, func() error { pulses++; return nil })
			if (err == nil) != tc.ok || pulses != tc.pulses || len(s.ops) != 0 {
				t.Fatal(err, pulses, s.ops)
			}
		})
	}
}

func bytesToStatus(b []byte) []step {
	var ops []step
	for _, v := range b {
		ops = append(ops, step{2, v})
	}
	return ops
}

func TestStreamQueue(t *testing.T) {
	var s Server
	s.session.active = true
	s.session.expires = time.Now().Add(Lease)
	request := func(op byte, data ...byte) Packet {
		req := Packet{Code: op, Seq: 42}
		req.N = copy(req.Data[:], data)
		var res Packet
		s.Handle(&req, &res)
		return res
	}
	if r := request(Start, 0x34, 0x12, 128, 127); r.Code != 0 {
		t.Fatal(r)
	}
	if r := request(Frame, 3, 0); r.Code != Failed {
		t.Fatal("allowed concurrent C2")
	}
	var want, got bytes.Buffer
	for i := range 90 {
		b := bytes.Repeat([]byte{byte(i)}, 127)
		if len(s.stream.buf)-s.stream.used < len(b) {
			if s.Poll() {
				t.Fatal("polled without space")
			}
			for range 3 {
				r := request(Drain)
				got.Write(r.Data[:r.N])
			}
		}
		want.Write(b)
		s.stream.enqueue(b)
	}
	s.stream.stopped = true
	for {
		r := request(Stop)
		if r.Code == Stopped {
			break
		}
		if r.Code != 0 || r.N == 0 || s.Poll() {
			t.Fatal(r)
		}
		got.Write(r.Data[:r.N])
	}
	if !bytes.Equal(got.Bytes(), want.Bytes()) || s.stream.active {
		t.Fatal("lost output or remained active")
	}
	if r := request(Drain); r.Code != Failed {
		t.Fatal("accepted stale drain")
	}
}

func TestStreamExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Server
		s.stream.start(1, 128, 32)
		s.stream.enqueue([]byte("tail"))
		time.Sleep(3 * time.Second)
		if s.Poll() || s.stream.err == nil {
			t.Fatal("abandoned session still polling")
		}
		var r Packet
		s.Handle(&Packet{Code: Stop}, &r)
		if string(r.Data[:r.N]) != "tail" || s.Poll() {
			t.Fatal(r)
		}
		s.Handle(&Packet{Code: Stop}, &r)
		if r.Code != Failed || s.stream.active {
			t.Fatal(r)
		}
	})
}

type captureFixture struct {
	active bool
	data   []byte
}

func (f *captureFixture) Start() { f.active = true }
func (f *captureFixture) Stop()  { f.active = false }
func (f *captureFixture) Read() (byte, bool, error) {
	if len(f.data) == 0 {
		return 0, false, nil
	}
	b := f.data[0]
	f.data = f.data[1:]
	return b, true, nil
}

func TestC2DCapture(t *testing.T) {
	f := &captureFixture{data: []byte{0, 255, 'a'}}
	s := Server{Capture: f}
	request := func(code byte) Packet {
		t.Helper()
		var reply Packet
		s.Handle(&Packet{Code: code}, &reply)
		if reply.Code != 0 {
			t.Fatalf("command %d: %s", code, reply.Data[:reply.N])
		}
		return reply
	}
	request(CaptureC2D)
	if !f.active || !s.Poll() || !s.Poll() {
		t.Fatal("no capture")
	}
	if err := s.execute(Reset, nil, &Packet{}); err == nil {
		t.Fatal("accepted C2 traffic")
	}
	b := request(Drain)
	if !bytes.Equal(b.Data[:b.N], []byte{0, 255}) || !s.Poll() {
		t.Fatal("bad drain")
	}
	b = request(Stop)
	if b.N != 1 || b.Data[0] != 'a' || f.active || s.Poll() {
		t.Fatal("bad tail")
	}
	if request(Stop).N != 0 || s.stream.active {
		t.Fatal("still streaming")
	}
	request(CaptureC2D)
	request(Hello)
	if f.active || s.stream.active {
		t.Fatal("capture survived reconnect")
	}
	request(CaptureC2D)
	s.stream.expires = time.Time{}
	if s.Poll() || f.active || s.stream.err == nil {
		t.Fatal("capture survived timeout")
	}
	request(Hello)
	request(CaptureC2D)
	s.stream.used = len(s.stream.buf)
	f.data = []byte{'x'}
	if s.Poll() || f.active || s.stream.err == nil {
		t.Fatal("silent overflow")
	}
}

type resetFrames struct{ frames [][2]byte }

func (f *resetFrames) Frame(op, b byte) (byte, error) {
	f.frames = append(f.frames, [2]byte{op, b})
	return 0, nil
}
func (*resetFrames) Pulse() error { panic("unexpected pulse") }
func (*resetFrames) Reset() error { panic("unexpected physical reset") }

func TestBootC2D(t *testing.T) {
	f := new(resetFrames)
	c := new(captureFixture)
	s := Server{Bus: Bus{Engine: f}, Capture: c}
	var reply Packet
	s.Handle(&Packet{Code: BootC2D}, &reply)
	want := [][2]byte{{3, c2wire.FPCTL}, {1, 2}, {1, 0}}
	if reply.Code != 0 || !c.active || !slices.Equal(f.frames, want) {
		t.Fatalf("capture %v after %x, reply %v", c.active, f.frames, reply)
	}
}

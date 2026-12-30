package probe

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/addrummond/djnz51/internal/picoprobe"
)

var errPicoStopped = errors.New("Pico stopped at user breakpoint")

type picoSerial interface {
	io.ReadWriteCloser
	SetDeadline(time.Time) error
}

type picoLink struct {
	picoSerial
	mu          sync.Mutex
	seq         byte
	interrupted bool
}

func (d Device) openPico() (*picoLink, error) {
	f, err := (Device{Port: d.Port}).OpenConsole(115200)
	if err != nil {
		return nil, err
	}
	if err = lockPico(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("claim Pico: %w", err)
	}
	p := &picoLink{picoSerial: f, seq: byte(time.Now().UnixNano())}
	reply, err := p.request(picoprobe.Hello, nil)
	if err == nil && string(reply) != picoprobe.Version {
		err = fmt.Errorf("unexpected firmware %q, expected %s", reply, picoprobe.Version)
	}
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("Pico handshake on %s: %w", d.Port, err)
	}
	return p, nil
}

func (p *picoLink) request(code byte, d []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(d) > picoprobe.Max {
		return nil, fmt.Errorf("oversized Pico request")
	}
	p.seq++
	req := picoprobe.Packet{Seq: p.seq, Code: code}
	req.N = copy(req.Data[:], d)
	var buf picoprobe.Buffer
	if err := p.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return nil, err
	}
	packet := req.Encode(&buf)
	n, err := p.Write(packet)
	if err != nil {
		return nil, err
	}
	if n != len(packet) {
		return nil, io.ErrShortWrite
	}
	var dec picoprobe.Decoder
	var res picoprobe.Packet
	for {
		n, err := p.Read(buf[:])
		if err != nil {
			return nil, fmt.Errorf("Pico command %d: %w", code, err)
		}
		for _, v := range buf[:n] {
			if dec.Push(v, &res) {
				if res.Seq != req.Seq {
					return nil, fmt.Errorf("Pico reply out of sequence")
				}
				if (code == picoprobe.Drain || code == picoprobe.Stop) && res.Code == picoprobe.Stopped {
					return nil, errPicoStopped
				}
				if res.Code == picoprobe.Interrupted {
					p.interrupted = true
				}
				if res.Code != 0 {
					return nil, fmt.Errorf("Pico: %s", res.Data[:res.N])
				}
				return res.Data[:res.N], nil
			}
		}
	}
}

func (p *picoLink) frame(op, v byte) (byte, error) {
	b, err := p.request(picoprobe.Frame, []byte{op, v})
	if err != nil {
		return 0, err
	}
	if len(b) != 1 {
		return 0, fmt.Errorf("invalid Pico frame response")
	}
	return b[0], nil
}

func (p *picoLink) Address(v byte) error { _, err := p.frame(3, v); return err }

func (p *picoLink) WriteData(v byte) error { _, err := p.frame(1, v); return err }

func (p *picoLink) ReadData() (byte, error) { return p.frame(0, 0) }

func (p *picoLink) Status() (byte, error) { return p.frame(2, 0) }

func (p *picoLink) transfer(ctx context.Context, b []byte, write bool) error {
	for len(b) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(picoprobe.Max, len(b))
		op, d, want := picoprobe.Receive, []byte{byte(n)}, n
		if write {
			op, d, want = picoprobe.Send, b[:n], 0
		}
		reply, err := p.request(op, d)
		if err != nil {
			return err
		}
		if len(reply) != want {
			return fmt.Errorf("Pico transfer returned %d bytes, expected %d", len(reply), want)
		}
		if !write {
			copy(b, reply)
		}
		b = b[n:]
	}
	return nil
}

// PicoConsole holds one USB connection across flash and capture. Arm
// the receiver while the target is still in programming mode.
func (d Device) PicoConsole(ctx context.Context, baud int, duration time.Duration, image *Image, options ProgramOptions, log, out io.Writer, input io.Reader) error {
	if !d.Pico {
		return fmt.Errorf("expected Pico transport")
	}
	if baud < 1200 || baud > 115200 {
		return fmt.Errorf("Pico console requires 1200–115200 baud")
	}
	p, err := d.openPico()
	if err != nil {
		return err
	}
	defer p.Close()
	var rate [picoprobe.UARTHeader]byte
	binary.LittleEndian.PutUint32(rate[:], uint32(baud))
	rate[4] = 1
	start := func() error {
		_, err := p.request(picoprobe.UART, rate[:])
		return err
	}
	if image != nil {
		err = withFlash(ctx, func(run operation) error { return stableIdentity(p, run) }, image.profile.Name, func(port c2Port) error {
			if err := port.program(ctx, image.profile, image.data, options, log); err != nil {
				return err
			}
			// Switching the RX mux can start a partial character. Allow
			// it to finish and drain again before releasing target reset.
			if err := start(); err != nil {
				return err
			}
			time.Sleep(12 * time.Second / time.Duration(baud))
			return start()
		})
	} else {
		err = start()
	}
	if err != nil {
		return err
	}
	if duration > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
	}
	return p.uartConsole(ctx, baud, input, out)
}

// Only the polling loop accesses USB. A blocked terminal read must not
// stall RX, and EOF leaves the target free to send its reply.
func (p *picoLink) uartConsole(ctx context.Context, baud int, input io.Reader, out io.Writer) error {
	type chunk struct {
		data []byte
		err  error
	}
	var pending chan chunk
	if input != nil {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		pending = make(chan chunk)
		go func() {
			// Limit each blocking UART write to about 10 ms at low baud.
			size := min(picoprobe.Max-picoprobe.UARTHeader, baud/1000)
			for ctx.Err() == nil {
				buf := make([]byte, size)
				n, err := input.Read(buf)
				select {
				case pending <- chunk{buf[:n], err}:
				case <-ctx.Done():
					return
				}
				if err != nil {
					return
				}
			}
		}()
	}
	var rate [picoprobe.UARTHeader]byte
	binary.LittleEndian.PutUint32(rate[:], uint32(baud))
	for ctx.Err() == nil {
		var tx chunk
		select {
		case tx = <-pending:
		default:
		}
		b, err := p.request(picoprobe.UART, append(rate[:], tx.data...))
		if err != nil {
			return err
		}
		if len(b) != 0 {
			n, err := out.Write(b)
			if err != nil {
				return err
			}
			if n != len(b) {
				return io.ErrShortWrite
			}
		}
		if tx.err != nil && tx.err != io.EOF {
			return fmt.Errorf("serial transmit: %w", tx.err)
		}
		if len(b) == 0 && len(tx.data) == 0 {
			time.Sleep(time.Millisecond)
		}
	}
	return nil
}

// Start autonomous polling once. The Pico services traps even while no
// USB request is in flight. Stop freezes the FIFO before we drain its tail.
func (p *picoLink) service(ctx context.Context, h *hostConsole, deadline time.Time) (err error) {
	args := []byte{byte(h.pc), byte(h.pc >> 8), byte(h.length), byte(h.capacity)}
	if _, err = p.request(picoprobe.Start, args); err != nil {
		return err
	}
	return p.drainStream(ctx, h, deadline)
}

func (p *picoLink) drainStream(ctx context.Context, h *hostConsole, deadline time.Time) (err error) {
	defer func() {
		// Always release bus ownership, including after a failed write to
		// stdout. Preserve the original failure when Stop repeats it.
		var tailErr error
		for {
			b, e := p.request(picoprobe.Stop, nil)
			if e != nil || len(b) == 0 {
				if tailErr != nil {
					err = tailErr
				}
				if e != nil && (err == nil || err == context.Canceled || err == errWaitExpired || err == errPicoStopped) {
					err = e
				}
				return
			}
			if tailErr == nil && (err == context.Canceled || err == errWaitExpired) {
				tailErr = h.output(b)
			}
		}
	}()
	for {
		if err = ctx.Err(); err != nil {
			return err
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			return errWaitExpired
		}
		b, e := p.request(picoprobe.Drain, nil)
		if e != nil {
			return e
		}
		if len(b) == 0 {
			time.Sleep(3 * time.Millisecond)
			continue
		}
		if err = h.output(b); err != nil {
			return err
		}
	}
}

func (p *picoLink) reset() error {
	_, err := p.request(picoprobe.Reset, nil)
	if err == nil {
		p.interrupted = false
	}
	return err
}

// Keep interactive prompts alive without interleaving USB exchanges.
// The probe owns the complete halt, step and register transactions so a
// dead client cannot leave the SB1 monitor halfway through a command.
func (p *picoLink) debug(ctx context.Context, boot bool, run func(*DebugSession) error) (err error) {
	op := picoprobe.Begin
	if boot {
		op = picoprobe.Boot
	}
	if _, err = p.request(op, nil); err != nil {
		return err
	}
	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		ticker := time.NewTicker(picoprobe.Lease / 4)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				done <- nil
				return
			case <-ticker.C:
				if _, e := p.request(picoprobe.KeepAlive, nil); e != nil {
					done <- e
					return
				}
			}
		}
	}()
	defer func() {
		close(stop)
		heartbeat := <-done
		_, e := p.request(picoprobe.End, nil)
		if e != nil {
			e = fmt.Errorf("Pico detach failed, check CPU and breakpoints: %w", e)
		}
		err = errors.Join(err, heartbeat, e)
	}()
	if err = ctx.Err(); err != nil {
		return err
	}
	cpu := debugCPU{newPort(p), context.WithoutCancel(ctx)}
	return run(&DebugSession{cpu: cpu})
}

func (p *picoLink) readDebug(cmd, addr byte, dst []byte) error {
	if len(dst) == 0 || len(dst) > picoprobe.Max || int(addr)+len(dst) > 256 {
		return fmt.Errorf("invalid Pico debug read")
	}
	b, err := p.request(picoprobe.DebugRead, []byte{cmd, addr, byte(len(dst))})
	if err != nil {
		return err
	}
	if len(b) != len(dst) {
		return fmt.Errorf("short Pico debug read")
	}
	copy(dst, b)
	return nil
}

// PicoC2DConsole keeps USB open across programming and capture. The
// passive receiver starts after the last programming frame releases GP3.
func (d Device) PicoC2DConsole(ctx context.Context, duration time.Duration, image *Image, options ProgramOptions, log, out io.Writer) error {
	if !d.Pico || options.DryRun || (image != nil && !image.profile.EFM8SB1()) {
		return fmt.Errorf("expected Pico SB1 capture")
	}
	p, err := d.openPico()
	if err != nil {
		return err
	}
	defer p.Close()
	if image != nil {
		err = withSB1Restart(ctx, func(run operation) error { return stableIdentity(p, run) }, func(port c2Port) error {
			return port.program(ctx, image.profile, image.data, options, log)
		}, func(port c2Port) error {
			_, err := p.request(picoprobe.BootC2D, nil)
			if err != nil && p.interrupted {
				return errors.Join(err, p.reset())
			}
			return err
		})
	} else {
		_, err = p.request(picoprobe.CaptureC2D, nil)
	}
	if err != nil {
		return err
	}
	var deadline time.Time
	if duration > 0 {
		deadline = time.Now().Add(duration)
	}
	err = p.drainStream(ctx, &hostConsole{out: out}, deadline)
	if err == errWaitExpired || err == context.Canceled {
		return nil
	}
	return err
}

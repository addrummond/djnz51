package probe

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

type debugBus struct {
	addr, ctl  byte
	replies    []byte
	writes     [][2]byte
	cancel     func()
	failResume bool
}

func (b *debugBus) Address(a byte) error  { b.addr = a; return nil }
func (b *debugBus) Status() (byte, error) { return 1, nil }
func (b *debugBus) WriteData(v byte) error {
	b.writes = append(b.writes, [2]byte{b.addr, v})
	if b.addr == 2 {
		if b.failResume && v == 0 {
			return errors.New("disconnected")
		}
		b.ctl = v
	}
	if b.cancel != nil && b.addr == 0xb4 && v == 9 {
		b.cancel()
	}
	return nil
}
func (b *debugBus) ReadData() (byte, error) {
	if b.addr == 2 {
		return b.ctl, nil
	}
	if b.addr != 0xb4 || len(b.replies) == 0 {
		return 0, fmt.Errorf("unexpected read of %#x", b.addr)
	}
	v := b.replies[0]
	b.replies = b.replies[1:]
	return v, nil
}
func (b *debugBus) connect(run operation) error {
	return run(newPort(b), Identification{DeviceID: 0x25})
}

func TestDebugStep(t *testing.T) {
	b := &debugBus{replies: []byte{13, 9, 13, 0x34, 0x12, 13, 13, 0x36, 0x12}}
	result, err := debugTarget(t.Context(), b.connect, DebugOptions{Steps: 1})
	want := [][2]byte{{2, 1}, {0xb4, 1}, {0xb4, 9}, {0xb4, 0x20}, {0xb4, 2}, {0xb4, 0}, {0xb4, 9}, {0xb4, 0x20}, {0xb4, 2}, {2, 0}}
	if err != nil || !slices.Equal(result.PCs, []uint16{0x1234, 0x1236}) || !slices.Equal(b.writes, want) {
		t.Fatalf("pcs %x writes %x err %v", result.PCs, b.writes, err)
	}
}
func TestDebugCleanup(t *testing.T) {
	b := &debugBus{ctl: 1}
	if _, err := debugTarget(t.Context(), b.connect, DebugOptions{}); err == nil || len(b.writes) != 0 {
		t.Fatal("disturbed halted CPU", err, b.writes)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b = &debugBus{cancel: cancel, replies: []byte{13, 9, 13, 0x34, 0x12}}
	if _, err := debugTarget(ctx, b.connect, DebugOptions{Steps: 1}); !errors.Is(err, context.Canceled) || b.ctl != 0 || len(b.replies) != 0 {
		t.Fatal("cancel", err, b.ctl)
	}
	b = &debugBus{replies: []byte{13, 9, 0xff}, failResume: true}
	if _, err := debugTarget(t.Context(), b.connect, DebugOptions{Steps: 1}); err == nil || !strings.Contains(err.Error(), "rejected") || !strings.Contains(err.Error(), "resume failed") {
		t.Fatal(err)
	}
}

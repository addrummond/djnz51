package probe

import (
	"syscall"
	"testing"
)

func TestUSBTransferMask(t *testing.T) {
	for _, code := range []uint32{0, 0xe00002eb} {
		const original uint32 = 4
		current := uint32(original)
		calls := 0
		b := macBulk{sigmask: func(op int32, set, old *uint32) int32 {
			switch op {
			case 1:
				*old = current
				current |= *set
			case 3:
				current = *set
			default:
				t.Fatal(op)
			}
			return 0
		}}
		err := b.transfer("write", func() uint32 {
			calls++
			if current != original|1<<(syscall.SIGURG-1) {
				t.Fatal(current)
			}
			return code
		})
		if (err != nil) != (code != 0) || calls != 1 || current != original {
			t.Fatalf("calls %d, mask %d, err %v", calls, current, err)
		}
	}
}

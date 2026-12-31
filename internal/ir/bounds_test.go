package ir

import "testing"

func TestUnsignedBoundsShiftCounts(t *testing.T) {
	const full = ^uint64(0)
	f := Func{
		Temps: []Type{UlongLong, UlongLong, UlongLong},
		Code: []Inst{
			{Op: OpConst, Dst: 0, Value: full},
			{Op: OpConst, Dst: 1},
			{Op: OpShr, Dst: 2, X: 0, Y: 1},
		},
	}
	// Exercise the analysis directly, including out-of-width IR counts
	// that would wrap to small values if truncated to a byte.
	for _, count := range []uint64{0, 1, 63, 64, 256, full} {
		f.Code[1].Value = count
		if got, want := f.UnsignedBounds(nil)[2], Bound(full>>count); got != want {
			t.Errorf("shift by %d: got %x, want %x", count, got, want)
		}
	}
	// A bound on a runtime count allows a shift by zero.
	f.Code[1] = Inst{Op: OpParam, Dst: 1}
	if got := f.UnsignedBounds(func(Inst) (Bound, bool) { return 7, true })[2]; got != Bound(full) {
		t.Fatalf("variable shift narrowed bound to %x", got)
	}
}

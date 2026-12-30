package main

import "testing"

func TestSearch(t *testing.T) {
	plain, withCopy := vocabulary(false), vocabulary(true)
	for _, tc := range []struct {
		ops  []instruction
		code string
		mask uint16
		size int
	}{
		{withCopy, "\xc3\x33", 511, 1},
		{plain, "\x95\xe0\x54\x10", 255, 3},
		{plain, "\x95\xe0\x54\x10", 511, -1},
		{withCopy, "\x95\xe0\x54\x10", 511, 3},
		{plain, "\x04\x14", 511, 0},
	} {
		ops := tc.ops
		input, err := evaluate(tc.code, ops)
		if err != nil {
			t.Fatal(err)
		}
		key := project(input, tc.mask)
		got := -1
		search(ops, 3, tc.mask, map[table][]string{key: {tc.code}}, func(_, code string) {
			got = len(code)
			result, err := evaluate(code, ops)
			if err != nil || project(result, tc.mask) != key {
				t.Fatalf("bad replacement %x", code)
			}
		})
		if got != tc.size {
			t.Errorf("%x: got length %d, want %d", tc.code, got, tc.size)
		}
	}
	if _, err := evaluate("\x54", plain); err == nil {
		t.Fatal("accepted truncated AND")
	}
	if _, err := evaluate("\x95\x90", plain); err == nil {
		t.Fatal("accepted port read")
	}
}

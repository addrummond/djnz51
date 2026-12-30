package bench

import (
	"reflect"
	"testing"

	"github.com/addrummond/djnz51/internal/sim"
)

func TestRandomReplay(t *testing.T) {
	for family, generate := range families {
		t.Run(family, func(t *testing.T) {
			for seed := uint64(1); seed <= 32; seed++ {
				src, b := generate(seed)
				replay, again := generate(seed)
				if src != replay || !reflect.DeepEqual(b, again) {
					t.Fatalf("seed %d did not replay", seed)
				}
				if len(b.Want) != 64 || len(b.Commands) != 65 || b.Commands[64].Command != sim.Finish {
					t.Fatalf("seed %d has incomplete trace", seed)
				}
				for i := 0; i < 64; i += 2 {
					lo, hi := b.Commands[i], b.Commands[i+1]
					if lo.Command != 1 || hi.Command != 2 || lo.Sample != hi.Sample {
						t.Fatalf("seed %d invalid word at %d", seed, i)
					}
				}
			}
		})
	}
}

func TestSDCCMailbox(t *testing.T) {
	const src = "request = command;\nwhile (1) {}\n"
	const listing = `     00000008  _command   test
     00000009  _sample    test
     0000000A  _response  test
C:   00000011  C$mix.c$1$0_0$2  mix
C:   00000012  C$test.c$10$0_0$2 test
C:   000000C6  C$test.c$1$2_0$7  test
C:   000000CE  C$test.c$2$4_0$9  test
`
	want := sim.Mailbox{Ready: 0xc6, Done: 0xce, Command: 8, Sample: 9, Response: 10}
	if box, err := sdccMailbox(src, []byte(listing)); err != nil || box != want {
		t.Fatalf("got %+v, %v", box, err)
	}
	if _, err := sdccMailbox("\n"+src, []byte(listing)); err == nil {
		t.Fatal("accepted missing debug location")
	}
}

func TestLiveRandom(t *testing.T) {
	for family, generate := range families {
		t.Run(family, func(t *testing.T) {
			for seed := uint64(1); seed <= 8; seed++ {
				if err := randomCase(generate, t.TempDir(), seed, false, nil); err != nil {
					t.Fatalf("seed %d: %v", seed, err)
				}
			}
		})
	}
}

// Seed 1 adds -128 to 51618 and XORs only the low byte with 145.
func TestNegativePromotion(t *testing.T) {
	_, b := generatePromotion(1)
	if b.Want[0] != 0xb3 || b.Want[1] != 0xc9 {
		t.Fatalf("first result %x, want 0xc9b3 in little endian", b.Want[:2])
	}
}

// For input 1, both pointers select b. After b |= 164 the two reads
// through q must both see 164. Their sum narrows to 72, leaving bit 5
// clear. The final low byte is 164 ^ 164, and the high byte is 164*164
// reduced modulo 256.
func TestMutationAliasedReads(t *testing.T) {
	_, trace := generateMutation(4)
	if trace.Commands[2].Sample != 1 || trace.Want[2] != 0 || trace.Want[3] != 16 {
		t.Fatalf("second word: got %x, want 0010 in little endian", trace.Want[2:4])
	}
}

// At sample 3, p points to b and q points to a. The test reads *p (6),
// but the multiplication must square a (228). Its low byte is 16.
func TestMutationDistinctOperands(t *testing.T) {
	const seed = 1605
	_, trace := generateMutation(seed)
	if trace.Commands[6].Sample != 3 || trace.Want[6] != 244 || trace.Want[7] != 16 {
		t.Fatalf("fourth result %x, want 0x10f4 in little endian", trace.Want[6:8])
	}
	if err := randomCase(generateMutation, t.TempDir(), seed, false, nil); err != nil {
		t.Fatal(err)
	}
}

// Both limits count the entire driver and generated translation unit.
// These seeds exercise multiplication by +/-1 and a divisor of (y-y)|1.
func TestRandomSizeRegressions(t *testing.T) {
	for _, tc := range []struct {
		family string
		limit  int
	}{{"signed", 432}, {"expression", 376}} {
		t.Run(tc.family, func(t *testing.T) {
			var sizes sizeComparison
			if err := checkRandomCase(families[tc.family], t.TempDir(), 1, false, nil, &sizes); err != nil {
				t.Fatal(err)
			}
			if sizes.normal == 0 || sizes.normal > tc.limit {
				t.Fatalf("seed 1: %d bytes, size budget %d", sizes.normal, tc.limit)
			}
		})
	}
}

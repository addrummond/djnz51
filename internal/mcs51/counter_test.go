package mcs51

import (
	"strings"
	"testing"
)

// Sweep the full Cartesian product, including a falling limit, the
// promoted increment 256 and the divisor 256.
func TestByteCounterChoices(t *testing.T) {
	for _, tc := range []struct {
		expr string
		mod  bool
	}{
		{"v < sample ? v+1 : 0", false},
		{"v+1 > sample ? 0 : v+1", false},
		{"(v+1) % (sample+1)", true},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			src := `volatile unsigned char command, sample, response;
			unsigned char v;
			void main(void){for(;;){
				if(command==3){for(;;){}}
				response=` + tc.expr + `;
				++v;
			}}`
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			if tc.mod {
				if strings.Count(out.Listing, "DIVAB") != 1 {
					t.Fatal(out.Listing)
				}
			} else if !strings.Contains(out.Listing, "ADDC ") {
				t.Fatal(out.Listing)
			}
			var in, want []byte
			for limit := range 256 {
				for v := range 256 {
					in = append(in, byte(limit))
					value := 0
					if tc.mod {
						value = (v + 1) % (limit + 1)
					} else if v < limit {
						value = v + 1
					}
					want = append(want, byte(value))
				}
			}
			runStorage(t, src, out, in, want)
		})
	}
}

func TestCounterConversionAndBranchOrder(t *testing.T) {
	for _, tc := range []struct {
		expr string
		want func(int) int
	}{
		{"v > sample ? 0 : v", func(v int) int {
			if v > 10 {
				return 0
			}
			return v
		}},
		{"v < 10 ? 0 : v+1", func(v int) int {
			if v < 10 {
				return 0
			}
			return v + 1
		}},
		{"(unsigned char)(v+1) > sample ? 0 : 1", func(v int) int {
			if (v+1)&255 > 10 {
				return 0
			}
			return 1
		}},
		{"(unsigned char)(v+1) % (sample+1)", func(v int) int { return ((v + 1) & 255) % 11 }},
	} {
		t.Run(tc.expr, func(t *testing.T) {
			src := `volatile unsigned char command, sample, response;
			unsigned char v;
			void main(void){for(;;){
				if(command==3){for(;;){}}
				response=` + tc.expr + `;
				++v;
			}}`
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			var in, want [256]byte
			for v := range in {
				in[v] = 10
				want[v] = byte(tc.want(v))
			}
			runStorage(t, src, out, in[:], want[:])
		})
	}
}

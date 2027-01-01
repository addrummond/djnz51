package mcs51

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/addrummond/djnz51/internal/emu"
	"github.com/addrummond/djnz51/internal/target"
)

// Record every volatile output, including intermediate calls in the other
// translation unit. Startup initializes the input before reaching main.
func headerWrites(t *testing.T, out Output, x byte) []byte {
	t.Helper()
	c := emu.CPU{Target: out.Map.Target}
	for a, b := range out.Image {
		c.Code[a] = b
	}
	c.Reset()
	var writes []byte
	for range 2000 {
		if int(c.PC) == out.Map.Code["main"] {
			c.IRAM[out.Map.Data["input"]] = x
			c.OnWrite = func(a, b byte) {
				if int(a) == out.Map.Data["output"] {
					writes = append(writes, b)
				}
			}
		}
		pc := c.PC
		if err := c.Step(); err != nil {
			t.Fatal(err)
		}
		if c.PC == pc {
			return writes
		}
	}
	t.Fatal("firmware did not return")
	return nil
}

func TestHeaderSharing(t *testing.T) {
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"../../benchmarks/header/main.c", "../../benchmarks/header/other.c"}
	for _, mode := range []string{"MASK", "POLL", "LOOKUP", "LOOP"} {
		t.Run(mode, func(t *testing.T) {
			var size int
			for _, shared := range []bool{false, true} {
				flags := []string{mode}
				if shared {
					flags = append(flags, "INLINE_LINKAGE")
				}
				out, err := CompileFilesWithOptions(paths, nil, flags, Options{Target: dev})
				if err != nil {
					t.Fatal(err)
				}
				if len(out.Warnings) != 0 {
					t.Fatalf("shared=%v: unexpected warnings: %v", shared, out.Warnings)
				}
				if shared && size > len(out.Image) {
					t.Fatalf("ordinary C %d bytes, shared %d", size, len(out.Image))
				}
				size = len(out.Image)
				for n := range 256 {
					if mode == "POLL" && n >= 128 {
						break
					}
					x := byte(n)
					var want []byte
					for _, v := range []byte{x, x + 1, x + 2, x} {
						switch mode {
						case "POLL":
							want = append(want, v)
							v = x
						case "LOOKUP":
							i := int(v % 16)
							v = byte(i * (i + 1) / 2)
						case "LOOP":
							// Remainder of the input polynomial times x^8.
							r := int(v) << 8
							for i := 7; i >= 0; i-- {
								if r&(256<<i) != 0 {
									r ^= 0x107 << i
								}
							}
							v = byte(r)
						default:
							v = 64 + v%8
						}
						want = append(want, v)
					}
					if got := headerWrites(t, out, x); !bytes.Equal(got, want) {
						t.Fatalf("shared=%t input=%d: got %v want %v", shared, n, got, want)
					}
				}
			}
		})
	}
}

func TestSharedTableCache(t *testing.T) {
	c := buildCache{dir: t.TempDir()}
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "a.c"), filepath.Join(dir, "b.c")}
	const h = `static const unsigned char table[]={%d,1,3,6,10,15,21,28,36,45,55,66,78,91,105,120};
static inline unsigned char get(unsigned char i){return table[i&15];}
`
	for _, v := range []byte{0, 42} {
		a := fmt.Sprintf(h, v) + `volatile unsigned char input,output; void other(void);
void main(void){output=get(input);other();output=get(input);}`
		b := fmt.Sprintf(h, 0) + `extern volatile unsigned char input,output;
void other(void){output=get(input);output=get(input);}`
		for i, s := range []string{a, b} {
			if err := os.WriteFile(paths[i], []byte(s), 0600); err != nil {
				t.Fatal(err)
			}
		}
		units, err := preprocess(paths, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := c.measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		if got := headerWrites(t, out, 0); !bytes.Equal(got, []byte{v, 0, 0, v}) {
			t.Fatal(got)
		}
	}
}

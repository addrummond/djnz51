package bench

import (
	"embed"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/sim"
)

// Keep the generated fixtures self-contained. Each compiler under test
// preprocesses the same C source, including its own standard headers.
//
//go:embed programs/*.c
var programs embed.FS

func program(name string, definitions ...string) string {
	data, err := programs.ReadFile("programs/" + name + ".c")
	if err != nil {
		panic(err)
	}
	var src strings.Builder
	for _, def := range definitions {
		src.WriteString("#define ")
		src.WriteString(def)
		src.WriteByte('\n')
	}
	src.Write(data)
	return src.String()
}

// Each sample updates one of four persistent words. Read the high byte
// separately so every bit is observable without rerunning the calculation.
var driver = program("driver")

// Both operands are unsigned int (16 bits on all three targets). Bound
// signed conversions before the cast and keep every divisor nonzero.
type operation struct {
	expr string
	eval func(x, y uint16) uint16
}

var operations = []operation{
	{"x + y", func(x, y uint16) uint16 { return x + y }},
	{"x - y", func(x, y uint16) uint16 { return x - y }},
	{"x ^ y", func(x, y uint16) uint16 { return x ^ y }},
	{"x * y", func(x, y uint16) uint16 { return x * y }},
	{"x / (y | 1u)", func(x, y uint16) uint16 { return x / (y | 1) }},
	{"x % (y | 1u)", func(x, y uint16) uint16 { return x % (y | 1) }},
	{"x << (y & 15u)", func(x, y uint16) uint16 { return x << (y & 15) }},
	{"x >> (y & 15u)", func(x, y uint16) uint16 { return x >> (y & 15) }},
	{"(x & 255u) | (y << 8)", func(x, y uint16) uint16 { return x&255 | y<<8 }},
	{"((int)(x & 32767u) - 16384) / (int)((y & 255u) + 1u)", func(x, y uint16) uint16 { return uint16((int(x&32767) - 16384) / (int(y&255) + 1)) }},
	{"((int)(x & 32767u) - 16384) % (int)((y & 255u) + 1u)", func(x, y uint16) uint16 { return uint16((int(x&32767) - 16384) % (int(y&255) + 1)) }},
}

func generateArithmetic(seed uint64, opts ...reduction) (string, batch) {
	r := rand.New(rand.NewPCG(seed, 81))
	pick := func() operation { return operations[r.IntN(len(operations))] }
	a, b, c, d := pick(), pick(), pick(), pick()
	k := uint16(r.Uint32())
	// Keep both operands live across the final operation in half the cases.
	// A small quotient or a zero product can otherwise hide earlier errors.
	if seed%2 == 0 {
		last := d
		d = operation{"(" + last.expr + ") + (x ^ (y + 12345u))", func(x, y uint16) uint16 {
			return last.eval(x, y) + (x ^ (y + 12345))
		}}
	}
	simplifyOperations(opts, &a, &b, &c, &d)
	src := program("arithmetic",
		fmt.Sprintf("KEY %du", k),
		"UPDATE_X "+a.expr,
		"THEN_Y "+b.expr,
		"ELSE_Y "+c.expr,
		"RESULT "+d.expr,
	)
	return src, wordTrace(r, func(x, y uint16, _ *[4]uint16) uint16 {
		y ^= k
		for range 3 {
			x = a.eval(x, y)
			if x < y {
				y = b.eval(x, y)
			} else {
				y = c.eval(x, y)
			}
			x ^= k
		}
		return d.eval(x, y)
	}, opts...)
}

func wordTrace(r *rand.Rand, mix func(uint16, uint16, *[4]uint16) uint16, opts ...reduction) batch {
	var history [4]uint16
	var trace batch
	values := []byte{0, 1, 2, 3, 127, 128, 254, 255, 0, 255, 85, 170}
	for range 20 {
		values = append(values, byte(r.Uint32()))
	}
	if len(opts) > 0 && opts[0].samples != nil {
		values = opts[0].samples
	}
	for _, v := range values {
		res := mix(uint16(v)*257, history[v&3], &history)
		history[v&3] = res
		trace.Commands = append(trace.Commands, sim.Command{Command: 1, Sample: v}, sim.Command{Command: 2, Sample: v})
		trace.Want = append(trace.Want, byte(res), byte(res>>8))
	}
	trace.Commands = append(trace.Commands, sim.Command{Command: sim.Finish})
	return trace
}

type generator func(uint64, ...reduction) (string, batch)

var families = map[string]generator{
	"arithmetic": generateArithmetic,
	"alias":      generateAlias,
	"expression": generateExpression,
	"mutation":   generateMutation,
	"promotion":  generatePromotion,
	"pressure":   generatePressure,
	"signed":     generateSigned,
	"wide":       generateWide,
	"variadic":   generateVariadic,
}

func Random(family string, seed uint64, count int, sdcc, keil, sizes bool) error {
	gen := families[family]
	if gen == nil {
		return fmt.Errorf("unknown family %q", family)
	}
	if count < 1 {
		return fmt.Errorf("count must be positive")
	}
	var tools *keilTools
	if keil || sizes {
		var err error
		tools, err = configureKeil()
		if err != nil {
			return err
		}
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	larger := 0
	for offset := range count {
		current := seed + uint64(offset)
		dir, err := os.MkdirTemp(root, "random-")
		if err != nil {
			return err
		}
		var comparison *sizeComparison
		if sizes {
			comparison = new(sizeComparison)
		}
		if err = checkRandomCase(gen, dir, current, sdcc, tools, comparison); err != nil {
			return fmt.Errorf("%s seed %d (%s): %w", family, current, dir, err)
		}
		if sizes {
			fmt.Printf("%s seed %d: djnz51 %d, C51 SPEED %d, SIZE %d, %+d bytes\n", family, current, comparison.normal, comparison.speed, comparison.size, comparison.delta())
			if comparison.delta() > 0 {
				fmt.Printf("larger image retained in %s\n", dir)
				larger++
				continue
			}
		}
		if err = os.RemoveAll(dir); err != nil {
			return err
		}
	}
	if larger != 0 {
		return fmt.Errorf("%d of %d %s programs exceed the smallest C51 image", larger, count, family)
	}
	return nil
}

func randomCompile(p *ir.Program, name string, seed uint64) (mcs51.Output, error) {
	var fixed map[string]string
	switch name {
	case "IDATA", "XDATA":
		fixed = map[string]string{"history": name, "result": name}
	case "seeded":
		r := rand.New(rand.NewPCG(seed, 0xc81))
		spaces := []string{"DATA", "IDATA", "XDATA"}
		fixed = map[string]string{"history": spaces[r.IntN(len(spaces))], "result": spaces[r.IntN(len(spaces))]}
	}
	return mcs51.CompileProbe(p, name, fixed)
}

func randomCase(gen generator, dir string, seed uint64, sdcc bool, tools *keilTools) error {
	return checkRandomCase(gen, dir, seed, sdcc, tools, nil)
}

type sizeComparison struct{ normal, speed, size int }

func (c sizeComparison) delta() int { return c.normal - min(c.speed, c.size) }

func checkRandomCase(gen generator, dir string, seed uint64, sdcc bool, tools *keilTools, comparison *sizeComparison) error {
	src, trace := gen(seed)
	w := workload{name: "random", generated: []batch{trace}}
	for _, file := range []sourceFile{{"test.c", []byte(driver)}, {"mix.c", []byte(src)}} {
		path := filepath.Join(dir, file.Name)
		if err := os.WriteFile(path, file.Data, 0600); err != nil {
			return err
		}
		w.units = append(w.units, path)
	}
	p, err := mcs51.ParseFiles(w.units, nil, nil)
	if err != nil {
		return err
	}
	var failures []string
	for _, name := range []string{"normal", "trial", "baseline", "registers", "nested", "IDATA", "XDATA", "seeded"} {
		out, err := randomCompile(p, name, seed)
		if err == nil {
			err = checkOutput(w, p, out, filepath.Join(dir, name+".hex"))
			err = reduceFailure(err, gen, dir, seed, name)
		}
		if comparison != nil && name == "normal" && err == nil {
			comparison.normal = len(out.Image)
		}
		if err != nil {
			failures = append(failures, "djnz51 "+name+": "+err.Error())
		}
	}
	if sdcc {
		if err := checkSDCC(dir, w); err != nil {
			failures = append(failures, "sdcc: "+err.Error())
		}
	}
	if tools != nil {
		in, err := readInputs(w)
		if err != nil {
			return err
		}
		if comparison != nil {
			// Each build checks its simulator trace before reporting a size.
			for _, mode := range modes {
				path := filepath.Join(dir, mode)
				if err := os.Mkdir(path, 0700); err != nil {
					return err
				}
				m, err := tools.build(path, mode, in)
				if err != nil {
					failures = append(failures, "keil "+mode+": "+err.Error())
					continue
				}
				if mode == "SPEED" {
					comparison.speed = m.Bytes
				} else {
					comparison.size = m.Bytes
				}
			}
		} else if _, err = tools.build(dir, "SPEED", in); err != nil {
			failures = append(failures, "keil: "+err.Error())
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%s", strings.Join(failures, "\n"))
	}
	return nil
}

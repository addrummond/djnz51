package mcs51

import (
	"crypto/sha256"
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/asm51"
	"github.com/addrummond/djnz51/internal/ir"
)

// SpeedProfile is the subset of djnz51 sim -json used for layout selection.
// Only the size image has the PC assignments recorded by the profiler.
type SpeedProfile struct {
	Target      string
	ImageSHA256 string
	Profile     []ProfileHit
}

type ProfileHit struct {
	PC   uint16
	Hits uint64
}

func speedWeights(p *ir.Program, base Output, profile *SpeedProfile) (map[string]int, error) {
	hits := map[int]uint64{}
	if profile != nil {
		b, err := base.Image.Encode()
		if err != nil {
			return nil, err
		}
		if profile.Target != base.Map.Target.Name {
			return nil, fmt.Errorf("speed profile requires a matching target (profile %q, build %q)", profile.Target, base.Map.Target.Name)
		}
		if profile.ImageSHA256 != fmt.Sprintf("%x", sha256.Sum256(b)) || len(profile.Profile) == 0 {
			return nil, fmt.Errorf("speed profile requires djnz51 sim -json from the matching -speed=0 image")
		}
		for _, v := range profile.Profile {
			if _, mapped := base.Image[uint32(v.PC)]; !mapped || v.Hits == 0 || hits[int(v.PC)] != 0 {
				return nil, fmt.Errorf("invalid profile entry for PC 0x%04X", v.PC)
			}
			hits[int(v.PC)] = v.Hits
		}
	}
	weights := map[string]int{}
	for _, f := range p.Funcs {
		if f.Hot == 0 {
			continue
		}
		// A single-use void helper may have disappeared into its caller.
		// Score its surviving caller so optimizations inside the copy count.
		name := f.Name
		for {
			if _, ok := base.Map.FunctionBytes[name]; ok {
				break
			}
			caller := ""
			for _, fn := range p.Funcs {
				for _, i := range fn.Code {
					if i.Op == ir.OpCall && i.Name == name {
						caller = fn.Name
						break
					}
				}
			}
			if caller == "" {
				break
			}
			name = caller
		}
		w := f.Hot
		if profile != nil {
			start := base.Map.Code[name]
			var peak uint64
			for pc := start; pc < start+base.Map.FunctionBytes[name]; pc++ {
				peak = max(peak, hits[pc])
			}
			w *= int(min(peak, 1<<16))
		}
		weights[name] = max(w, weights[name])
	}
	return weights, nil
}

type regionSpan struct {
	key        string
	start, end int
}

type loopSpan struct{ start, end, count int }

// Estimate a traversal, not a deadline. Count both arms of a conditional,
// each join once and each callee per call site. Back edges with unknown
// counts cost one traversal. Count proven loops and the narrow shift
// kernel at their actual multiplicity. Saturate pathological call graphs.
func speedCost(out Output, weights map[string]int) int64 {
	const ceiling = 1 << 30
	dev := out.Map.Device()
	var costs [256]int
	for op := range costs {
		costs[op], _ = dev.Timing(byte(op))
	}
	_, taken := dev.Timing(0xd8)
	extra := map[int]int{}
	for label, pc := range out.Map.Code {
		// The first copy of a shared loop also labels the helper body.
		// Charge the repeated iterations to its call site only.
		if _, shared := out.Map.Code[label+".shared"]; shared {
			continue
		}
		n := out.shiftCounts[strings.TrimSuffix(label, ".shared")]
		if n < 2 {
			continue
		}
		if strings.HasSuffix(label, ".bits") {
			// Each multiply step shifts both four-byte operands. Charge
			// at least the eight load/rotate/store triples and the loop
			// branch, independent of how often the add path executes.
			extra[pc] = (8*(costs[0xe8]+costs[0x33]+costs[0xf8]) + costs[0xd8] + taken) * (n - 1)
		}
		if strings.HasSuffix(label, ".shift") {
			// A rotate loop has a straight-line body and
			// ends with DJNZ R0 back to the first instruction.

			body := 0
			for at := pc; at < pc+128; {
				a := uint32(at)
				op, ok := out.Image[a]
				if !ok {
					break
				}
				_, size, dst := asm51.Decode(at, []byte{op, out.Image[a+1], out.Image[a+2]})
				body += costs[op]
				if op == 0xd8 && dst == pc && n > 1 {
					extra[pc] = (body + taken) * (n - 1)
				}
				if size == 0 || dst >= 0 {
					break
				}
				at += size
			}
		}
		if strings.HasSuffix(label, ".right") || strings.HasSuffix(label, ".right.shared") {
			extra[pc] = (8 + taken) * (n - 1)
		}
	}
	cache := map[int]int{}
	var routine func(int) int
	instructionCost := func(pc int, op byte, dst int) int {
		cost := costs[op] + extra[pc]
		if dst >= 0 && (op == 0x12 || op&31 == 0x11) {
			cost += routine(dst)
		}
		for _, loop := range out.loops {
			if pc >= loop.start && pc < loop.end {
				cost = min(ceiling/loop.count, cost) * loop.count
				if dst == loop.start {
					_, penalty := dev.Timing(op)
					cost += penalty * (loop.count - 1)
				}
			}
		}
		return cost
	}
	routine = func(entry int) int {
		if n, ok := cache[entry]; ok {
			return n
		}
		cache[entry] = ceiling
		todo := []int{entry}
		seen := map[int]bool{}
		total := 0
		for len(todo) > 0 {
			pc := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if seen[pc] {
				continue
			}
			seen[pc] = true
			addr := uint32(pc)
			op, ok := out.Image[addr]
			if !ok {
				continue
			}
			_, size, dst := asm51.Decode(pc, []byte{op, out.Image[addr+1], out.Image[addr+2]})
			if dst >= 0 && op != 0x12 && op&31 != 0x11 {
				todo = append(todo, dst)
			}
			cost := instructionCost(pc, op, dst)
			total += cost
			if total >= ceiling {
				return ceiling
			}
			if size != 0 && op != 0x22 && op != 0x32 && op != 0x73 && op != 0x02 && op != 0x80 && op&31 != 1 {
				todo = append(todo, pc+size)
			}
		}
		cache[entry] = total
		return total
	}
	var sum int64
	for name, w := range weights {
		if w == 0 {
			continue
		}
		if strings.HasPrefix(name, "@region.") {
			for _, span := range out.regions {
				if span.key != name {
					continue
				}
				for pc := span.start; pc < span.end; {
					a := uint32(pc)
					op := out.Image[a]
					_, size, dst := asm51.Decode(pc, []byte{op, out.Image[a+1], out.Image[a+2]})
					cost := instructionCost(pc, op, dst)
					sum += int64(w) * int64(cost)
					pc += max(1, size)
				}
			}
			continue
		}
		if _, ok := out.Map.FunctionBytes[name]; !ok {
			return 1 << 62
		}
		sum += int64(w) * int64(routine(out.Map.Code[name]))
	}
	return sum
}

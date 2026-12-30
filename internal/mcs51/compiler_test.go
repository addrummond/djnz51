package mcs51

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/sim"
	"github.com/addrummond/djnz51/internal/testcases"
)

func TestCompileRAMBoundary(t *testing.T) {
	program := func(globals int) []byte {
		var source strings.Builder
		for i := range globals {
			fmt.Fprintf(&source, "volatile unsigned char g%d;\n", i)
		}
		source.WriteString("void main(void) {}\n")
		return []byte(source.String())
	}
	// The last two RAM bytes hold the reset-to-main return address.
	out, err := Compile(program(118), false)
	if err != nil {
		t.Fatal(err)
	}
	if out.Map.RAM != 126 || out.Map.Stack != 2 {
		t.Fatalf("RAM at boundary = %d, stack = %d", out.Map.RAM, out.Map.Stack)
	}
	p, err := ir.Parse(program(119))
	if err != nil {
		t.Fatal(err)
	}
	out, err = compileProgram(p, false)
	if err != nil || len(out.Map.Data) != 118 {
		t.Fatalf("expected one automatic spill, got %d direct globals, %v", len(out.Map.Data), err)
	}
	direct := map[string]string{}
	for _, g := range p.Globals {
		direct[g.Name] = "DATA"
	}
	out, err = compilePlaced(p, false, direct)
	if err == nil || !strings.Contains(err.Error(), "placement") {
		t.Fatalf("got %v, expected direct RAM overflow", err)
	}
	if len(out.Image) != 0 {
		t.Fatal("failed compilation returned image bytes")
	}
}

func TestCompileDeterministic(t *testing.T) {
	for _, trial := range []bool{false, true} {
		first, err := Compile([]byte(testcases.OffsetSample().Source), trial)
		if err != nil {
			t.Fatalf("trial=%t: %v", trial, err)
		}
		firstHEX, err := first.Image.Encode()
		if err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 5; i++ {
			next, err := Compile([]byte(testcases.OffsetSample().Source), trial)
			if err != nil {
				t.Fatal(err)
			}
			hex, err := next.Image.Encode()
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(firstHEX, hex) || first.Listing != next.Listing || !reflect.DeepEqual(first.Map, next.Map) {
				t.Fatal("repeated compilation changed HEX, map or listing")
			}
		}
	}
}

func TestLiveCompiledPrograms(t *testing.T) {
	tests := []struct {
		testcases.Program
		stackPath []string
	}{
		{testcases.RunningTotal(), []string{"main"}},
		{testcases.OffsetSample(), []string{"main", "above_128_unsigned", "delta"}},
	}
	for _, test := range tests {
		for _, trial := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/trial=%t", test.Name, trial), func(t *testing.T) {
				out := runProgram(t, test.Program, trial)
				stackBytes := 2 * (len(test.stackPath) - 1)
				if !reflect.DeepEqual(out.Map.StackPath, test.stackPath) || out.Map.Stack != stackBytes {
					t.Fatalf("stack bound = %d along %v, want %d along %v",
						out.Map.Stack, out.Map.StackPath, stackBytes, test.stackPath)
				}
			})
		}
	}
}

func TestLiveByteComparisons(t *testing.T) {
	for _, program := range testcases.ByteComparisons() {
		for _, trial := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/trial=%t", program.Name, trial), func(t *testing.T) {
				out := runProgram(t, program, trial)
				if program.PaddingWrites > 0 {
					checkDistantBranch(t, program.Source, out.Map)
				}
			})
		}
	}
}

func runProgram(t *testing.T, test testcases.Program, trial bool) Output {
	t.Helper()
	source := []byte(test.Source)
	out, err := Compile(source, trial)
	if err != nil {
		t.Fatal(err)
	}
	hex, err := out.Image.Encode()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "program.hex")
	if err := os.WriteFile(path, hex, 0o600); err != nil {
		t.Fatal(err)
	}
	var commands []sim.Command
	var want []byte
	for _, input := range test.Transactions {
		commands = append(commands, sim.Command{Command: input.Command, Sample: input.Sample})
		if input.Command != sim.Finish {
			want = append(want, input.Response)
		}
	}
	got, err := sim.Run(path, testMailbox(t, source, out.Map), commands)
	if err != nil {
		t.Fatal(err)
	}
	for i := range min(len(got), len(want)) {
		if got[i] != want[i] {
			t.Fatalf("response to command %d, sample %d = %d, want %d", i, commands[i].Sample, got[i], want[i])
		}
	}
	if len(got) != len(want) {
		t.Fatalf("received %d responses, want %d", len(got), len(want))
	}
	return out
}

func checkDistantBranch(t *testing.T, source string, symbols Map) {
	t.Helper()
	program, err := ir.Parse([]byte(source))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range program.Funcs {
		if f.Name != "main" {
			continue
		}
		for pc, inst := range f.Code {
			if inst.Op != ir.OpJz {
				continue
			}
			from, fromOK := symbols.Code[fmt.Sprintf("main.%d", pc+1)]
			to, toOK := symbols.Code[fmt.Sprintf("main.%d", inst.Target)]
			if fromOK && toOK && to-from > 127 {
				return
			}
		}
	}
	t.Fatal("test body did not place a conditional target outside short branch range")
}

func testMailbox(t *testing.T, source []byte, symbols Map) sim.Mailbox {
	t.Helper()
	program, err := ir.Parse(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range program.Funcs {
		if f.Name != "main" {
			continue
		}
		for index, inst := range f.Code {
			if inst.Op == ir.OpJmp && inst.Target == index {
				return sim.Mailbox{
					Ready:    uint16(symbols.Code["main"]),
					Done:     uint16(symbols.Code[fmt.Sprintf("main.%d", index)]),
					Command:  uint16(symbols.Data["command"]),
					Sample:   uint16(symbols.Data["sample"]),
					Response: uint16(symbols.Data["response"]),
				}
			}
		}
	}
	t.Fatal("test program needs an explicit stop loop")
	return sim.Mailbox{}
}

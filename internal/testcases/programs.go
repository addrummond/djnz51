// Package testcases holds portable fixtures shared by compiler tests.
package testcases

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/addrummond/djnz51/internal/cpp"
)

type Program struct {
	Name          string
	Source        string
	Transactions  []Transaction
	PaddingWrites int // Distinct volatile writes in the true arm, if any.
}

// Transaction describes a command, the number of expected sample reads, and
// its expected response. The finish command has no response.
type Transaction struct {
	Command, Sample, Reads, Response byte
}

const (
	sample = 1
	reset  = 2
	finish = 3
)

func RunningTotal() Program {
	return Program{
		Name:   "running total initializes and wraps",
		Source: runningTotal,
		Transactions: []Transaction{
			{sample, 0, 1, 0},
			{sample, 254, 1, 254},
			{sample, 1, 1, 255},
			{sample, 1, 1, 0},
			{sample, 7, 1, 7},
			{reset, 0, 0, 0},
			{sample, 4, 1, 4},
			{finish, 0, 0, 0},
		},
	}
}

func OffsetSample() Program {
	return Program{
		Name:   "nested calls preserve live signed and unsigned results",
		Source: offsetSample,
		Transactions: []Transaction{
			{sample, 0, 3, 2},
			{sample, 127, 3, 129},
			{sample, 128, 3, 128},
			{sample, 255, 3, 255},
			{finish, 0, 0, 0},
		},
	}
}

// ByteComparisons exercises both operand orders and branch outcomes with
// every input value. The distant cases have enough observable writes to
// exceed the signed displacement of a single short relative branch.
func ByteComparisons() []Program {
	var programs []Program
	for _, constant := range []int{0, 3, 255, 256} {
		for _, operator := range []string{"==", "!="} {
			for _, swapped := range []bool{false, true} {
				programs = append(programs, byteComparison(constant, operator, swapped, 0))
			}
		}
	}
	for _, operator := range []string{"==", "!="} {
		programs = append(programs, byteComparison(3, operator, false, 72))
	}
	return programs
}

func byteComparison(constant int, operator string, swapped bool, paddingWrites int) Program {
	var padding strings.Builder
	subject := "sample"
	if paddingWrites > 0 {
		subject = "input"
		// Distinct immediates keep the outliner from collapsing the long arm.
		for i := range paddingWrites {
			fmt.Fprintf(&padding, " WRITE(%d)", i)
		}
	}
	comparison := fmt.Sprintf("%s %s %d", subject, operator, constant)
	if swapped {
		comparison = fmt.Sprintf("%d %s %s", constant, operator, subject)
	}
	src, err := cpp.ProcessSource("<byte-comparison>", byteComparisonSource, []string{
		"COMPARISON=" + comparison, "PADDING=" + padding.String(),
		fmt.Sprintf("WRITES=%d", paddingWrites),
	}, nil)
	if err != nil {
		panic(err)
	}
	p := Program{
		Name:          comparison,
		Source:        string(src),
		PaddingWrites: paddingWrites,
	}
	for v := range 256 {
		var response byte
		if (v == constant) == (operator == "==") {
			response = 1
		}
		p.Transactions = append(p.Transactions, Transaction{sample, byte(v), 1, response})
	}
	p.Transactions = append(p.Transactions, Transaction{Command: finish})
	return p
}

//go:embed programs/byte_comparison.c
var byteComparisonSource []byte

const runningTotal = `
volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char request;
static unsigned char total;

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else if (request == 2) {
            total = 0;
            response = total;
        } else {
            total = total + sample;
            response = total;
        }
    }
}
`

const offsetSample = `
volatile unsigned char command;
volatile unsigned char sample;
volatile unsigned char response;
static unsigned char request;

static int delta(void) {
    return sample - 128;
}

static unsigned char above_128_unsigned(void) {
    return delta() > 128u;
}

void main(void) {
    while (1) {
        request = command;
        if (request == 3) {
            while (1) {}
        } else {
            response = (delta() < 0) + above_128_unsigned() + sample;
        }
    }
}
`

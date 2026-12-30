// Package bench compares complete, independently executed firmware images.
package bench

import (
	"encoding/json"
	"fmt"

	"github.com/addrummond/djnz51/internal/sim"
)

// Each row begins at reset. H includes a noncanonical true input.
var cases = [][2]string{
	{"000", "000"},
	{"H00000000000", "111111111100"},
	{"H000000000H0000000000", "111111111111111111110"},
	{"H0R0", "1100"},
	{"HH0000000000", "111111111110"},
}

func vectors() ([]sim.Command, []byte) {
	var cmds []sim.Command
	var want []byte
	for i, row := range cases {
		if i > 0 {
			cmds = append(cmds, sim.Command{Command: 2})
			want = append(want, 0)
		}
		for j, c := range row[0] {
			cmd := sim.Command{Command: 1}
			switch c {
			case 'H':
				cmd.Sample = 0x80
			case 'R':
				cmd.Command = 2
			}
			cmds = append(cmds, cmd)
			want = append(want, row[1][j]-'0')
		}
	}
	return append(cmds, sim.Command{Command: 3}), want
}

type batch struct {
	Commands []sim.Command
	Want     []byte
}

func (w workload) batches() []batch {
	if w.generated != nil {
		return w.generated
	}
	switch w.name {
	case format.name:
		return formatBatches(false)
	case combined.name:
		return formatBatches(true)
	case pixels.name:
		return pixelBatches()
	case sampling.name:
		return samplingBatches()
	}
	cmds, want := vectors()
	return []batch{{cmds, want}}
}

func vectorHash(w workload) string {
	batches := w.batches()
	var data []byte
	if w.name == debounce.name {
		// Preserve the existing debounce manifest hash.
		data, _ = json.Marshal([]any{batches[0].Commands, batches[0].Want})
	} else {
		data, _ = json.Marshal(batches)
	}
	return hash(data)
}

func pixelBatches() []batch {
	var result []batch
	add := func(operation byte, transform func(byte) byte) {
		var b batch
		for value := range 256 {
			x := byte(value)
			b.Commands = append(b.Commands, sim.Command{Command: operation, Sample: x})
			b.Want = append(b.Want, transform(x))
		}
		b.Commands = append(b.Commands, sim.Command{Command: sim.Finish})
		result = append(result, b)
	}
	add(1, pixelSplat)
	for n := range 8 {
		add(16+byte(n), func(x byte) byte { return x << n })
		add(24+byte(n), func(x byte) byte { return x >> n })
		add(32+byte(n), func(x byte) byte { return pixelSplat(x << n) })
		add(40+byte(n), func(x byte) byte { return pixelSplat(x >> n) })
	}
	return result
}

// Compute the oracle by duplicating each of the low four bits.
func pixelSplat(x byte) byte {
	var result byte
	for bit := range 4 {
		if x&(1<<bit) != 0 {
			result |= 3 << (bit * 2)
		}
	}
	return result
}

func check(path string, box sim.Mailbox, w workload) error {
	for _, b := range w.batches() {
		got, err := sim.Run(path, box, b.Commands)
		if err != nil {
			return err
		}
		for i := range min(len(got), len(b.Want)) {
			if got[i] != b.Want[i] {
				c := b.Commands[i]
				return &traceMismatch{i, c, got[i], b.Want[i]}
			}
		}
		if len(got) != len(b.Want) {
			return fmt.Errorf("incorrect trace length %d, want %d", len(got), len(b.Want))
		}
	}
	return nil
}

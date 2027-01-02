package mcs51

import (
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestMAX7219Build(t *testing.T) {
	dev, err := target.Parse("efm8bb31f64g")
	if err != nil {
		t.Fatal(err)
	}
	const root = "../../benchmarks/max7219/"
	paths := []string{
		root + "upstream/MAX7291-EFM8_main.c",
		root + "upstream/MAX7219_function.c",
		root + "upstream/Timer0_delay.c",
	}
	out, err := CompileFilesWithOptions(paths, []string{root + "compat"}, nil, Options{Target: dev})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out.Image[0]; !ok || out.Map.FunctionBytes["main"] == 0 {
		t.Fatal("MAX7219 image is missing the reset vector or main")
	}
}

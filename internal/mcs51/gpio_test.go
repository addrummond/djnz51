package mcs51

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

func TestGPIOBenchmark(t *testing.T) {
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"../../benchmarks/gpio/main.c"}
	source, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var requestLines []int
	for i, line := range strings.Split(string(source), "\n") {
		if strings.Contains(line, "gpio_p0_output(&plan,") {
			requestLines = append(requestLines, i+1)
		}
	}
	if len(requestLines) != 2 {
		t.Fatalf("expected two GPIO requests, found %d", len(requestLines))
	}
	for _, test := range []struct {
		name    string
		defines []string
	}{
		{name: "page0"},
		{name: "paged", defines: []string{"GPIO_PAGED"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			var src SourceListing
			plan, err := CompileFilesWithOptions(paths, nil, test.defines, Options{Target: dev, Listing: &src})
			if err != nil {
				t.Fatal(err)
			}
			direct, err := CompileFilesWithOptions(paths, nil, append(test.defines, "GPIO_DIRECT"), Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(plan.Image, direct.Image) {
				t.Fatalf("plan image:\n%s\ndirect image:\n%s", plan.Listing, direct.Listing)
			}
			writes := 0
			for row, line := range strings.Split(plan.Listing, "\n") {
				if !strings.Contains(line, "ORLDI [164 36]") && !strings.Contains(line, "ORLDI [212 36]") {
					continue
				}
				writes++
				references := map[int]bool{}
				for _, origin := range src.Shared[row] {
					if filepath.Base(origin.File) == "main.c" {
						references[origin.Line] = true
					}
				}
				for _, request := range requestLines {
					if !references[request] {
						t.Errorf("%s lacks GPIO request on source line %d: %v", line, request, src.Shared[row])
					}
				}
			}
			if writes != 2 {
				t.Fatalf("expected two immediate OR writes:\n%s", plan.Listing)
			}
		})
	}
}

func TestGPIOCrossUnitBuilder(t *testing.T) {
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	opts := Options{Target: dev}
	dir := t.TempDir()
	main := filepath.Join(dir, "main.c")
	builder := filepath.Join(dir, "builder.c")
	const mainSource = `#include <board/gpio.h>
void build_p0(struct gpio_p0_plan *plan);
static void configure_p0(void) {
    struct gpio_p0_plan plan = {0};
    build_p0(&plan);
    gpio_p0_apply_page0(plan);
}
void main(void) {
    configure_p0();
}
`
	const builderSource = `#include <board/gpio.h>
void build_p0(struct gpio_p0_plan *plan) {
    gpio_p0_output(plan, 2);
    gpio_p0_output(plan, 5);
}
`
	if err := os.WriteFile(main, []byte(mainSource), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(builder, []byte(builderSource), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := CompileFilesWithOptions([]string{main, builder}, nil, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := CompileFilesWithOptions([]string{"../../benchmarks/gpio/main.c"}, nil, []string{"GPIO_DIRECT"}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(plan.Image, direct.Image) {
		t.Fatalf("plan image:\n%s\ndirect image:\n%s", plan.Listing, direct.Listing)
	}
}

func TestGPIORequests(t *testing.T) {
	dev, err := target.Parse("efm8sb10f8g")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "gpio.c")
	compile := func(body string) (Output, error) {
		t.Helper()
		src := "#include <board/gpio.h>\nvoid main(void) { " + body + " }\n"
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return CompileFilesWithOptions([]string{path}, nil, nil, Options{Target: dev})
	}
	for _, test := range []struct {
		name, requests, direct string
	}{
		{"empty", "gpio_p0_apply(plan);", ""},
		{"skip only", "gpio_p0_skip(&plan, 7, true); gpio_p0_apply_page0(plan);", "P0SKIP |= 0x80;"},
		{"mixed mode", "gpio_p0_mode(&plan, 0, false); gpio_p0_mode(&plan, 7, true); gpio_p0_apply_page0(plan);", "P0MDOUT = (P0MDOUT & ~0x01) | 0x80;"},
		{"repeated request", "gpio_p0_output(&plan, 7); gpio_p0_output(&plan, 7); gpio_p0_apply_page0(plan);", "P0MDOUT |= 0x80; P0SKIP |= 0x80;"},
	} {
		t.Run(test.name, func(t *testing.T) {
			plan, err := compile("struct gpio_p0_plan plan = {0}; " + test.requests)
			if err != nil {
				t.Fatal(err)
			}
			direct, err := compile(test.direct)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(plan.Image, direct.Image) {
				t.Fatalf("plan image:\n%s\ndirect image:\n%s", plan.Listing, direct.Listing)
			}
		})
	}
	for _, test := range []struct {
		name, requests string
	}{
		{"invalid pin", "gpio_p0_output(&plan, 8);"},
		{"negative pin", "gpio_p0_output(&plan, -1);"},
		{"runtime pin", "gpio_p0_output(&plan, P0);"},
		{"runtime mask", "plan.push_pull = P0;"},
		{"mode conflict", "gpio_p0_output(&plan, 2); gpio_p0_mode(&plan, 2, false);"},
		{"skip conflict", "gpio_p0_skip(&plan, 2, false); gpio_p0_output(&plan, 2);"},
		{"conflicting masks", "plan.skip = 1; plan.route = 1;"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := compile("struct gpio_p0_plan plan = {0}; " + test.requests + " gpio_p0_apply_page0(plan);")
			if err == nil || !strings.Contains(err.Error(), "compile-time") {
				t.Fatalf("expected a compile-time diagnostic, got %v", err)
			}
		})
	}
}

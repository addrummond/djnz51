package mcs51

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/ir"
)

func TestRobustLink(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const header = `inline unsigned plus(unsigned a){return a+5u;}
 unsigned other(void);
 `
	const entry = `static volatile unsigned state=2;
 volatile unsigned answer;
 void main(void){
 __djnz51_metadata("link",0,1,"value",5);
 answer=plus(state);
 answer+=other();
 answer+=state;
 }`
	const other = `static volatile unsigned state=9;
 unsigned other(void){state++; return plus(state)+plus(3);}`
	cache := buildCache{dir: t.TempDir()}
	check := func(paths []string, want uint64) {
		t.Helper()
		units, err := preprocess(paths, nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		clean, err := (buildCache{}).measure(units, Options{})
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			got, err := cache.measure(units, Options{})
			if err != nil {
				t.Fatal(err)
			}
			compareArtifacts(t, got, clean)
		}
		m := imageMachine{t: t, out: clean, cpu: *atomicCPU(clean)}
		m.start()
		m.until("@halt")
		if m.read("answer") != want {
			t.Fatalf("linked answer %d want %d", m.read("answer"), want)
		}
	}
	check([]string{write("one.c", header+entry+strings.ReplaceAll(other, "state", "other_state"))}, 32)
	const include = "#include \"ops.h\"\n"
	a, b := write("main.c", include+entry), write("other.c", include+other)
	paths := []string{a, b}
	for _, edit := range []struct {
		from, to string
		want     uint64
	}{
		{"", "", 32}, {"5u", "6u", 35}, {"a+5u", "a^5u", 30}, {"unsigned a", "unsigned char a", 32}, {"", "", 32},
	} {
		write("ops.h", strings.Replace(header, edit.from, edit.to, 1))
		check(paths, edit.want)
		slices.Reverse(paths)
		check(paths, edit.want)
	}
	write("main.c", include+"unsigned other(void); static unsigned unused(void){return 99;}\n"+strings.Replace(entry, "volatile unsigned answer", "[[djnz51::xdata]] volatile unsigned answer", 1))
	check(paths, 32)
	write("other.c", include+"unsigned char other(void);\n"+other)
	if _, err := CompileFiles(paths, nil, nil, false); err == nil {
		t.Fatal("accepted conflicting declaration")
	}
}

// The child has a fresh address space and no persistent cache. Compare
// canonical HEX plus the complete metadata, including source provenance.
func TestRobustReproducible(t *testing.T) {
	if path := os.Getenv("DJNZ51_REPRO_CHILD"); path != "" {
		out, err := (buildCache{}).measure(reproUnits(), Options{})
		if err != nil {
			t.Fatal(err)
		}
		hex, err := out.Image.Encode()
		if err != nil {
			t.Fatal(err)
		}
		facts, err := json.Marshal(out.Map.Metadata)
		if err != nil || len(out.Map.Metadata) != 2 {
			t.Fatal(err, out.Map.Metadata)
		}
		if err = os.WriteFile(path, append(hex, facts...), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	var first []byte
	for i := range 3 {
		path := filepath.Join(t.TempDir(), fmt.Sprint(i))
		ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestRobustReproducible$")
		cmd.Env = append(os.Environ(), "DJNZ51_REPRO_CHILD="+path)
		log, err := cmd.CombinedOutput()
		cancel()
		if err != nil {
			t.Fatalf("%v %s", err, log)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if i > 0 && !bytes.Equal(first, got) {
			t.Fatal("different firmware or metadata across processes")
		}
		first = got
	}
}

func reproUnits() []ir.Unit {
	return []ir.Unit{
		{Name: "main.c", Source: []byte(`volatile unsigned x,y; unsigned f(unsigned);void main(void){
 __djnz51_metadata("cfg",0,1,"count",4);
 __djnz51_metadata("cfg",1,2,"count",5);
 y=f(x)+f(x+1u);}`)},
		{Name: "lib.c", Source: []byte(`unsigned f(unsigned v){return (v>>3)^(v*17u);}`)},
	}
}

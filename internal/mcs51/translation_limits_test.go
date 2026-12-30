package mcs51

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/target"
)

// C11 5.2.4.1 requires one program exercising all the minima together.
// The 65535-byte object requirement applies only to hosted implementations.
func TestFreestandingTranslationLimits(t *testing.T) {
	dir := t.TempDir()
	write := func(name, src string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for i := 15; i >= 1; i-- {
		body := "#define DEEPEST 1\n"
		if i < 15 {
			body = fmt.Sprintf("#include \"h%d.h\"\n", i+1)
		}
		write(fmt.Sprintf("h%d.h", i), body)
	}
	var b strings.Builder
	emit := func(format string, args ...any) { fmt.Fprintf(&b, format, args...) }
	emit("#include \"h1.h\"\n")
	emit("%s#define NESTED 1\n%s", strings.Repeat("#if 1\n", 63), strings.Repeat("#endif\n", 63))
	for i := 0; i < 4095; i++ {
		emit("#define M%d %d\n", i, i)
	}
	for i := 0; i < 4095; i++ {
		emit("extern int ext%d;\n", i)
	}
	internal, external, macro := strings.Repeat("i", 62), strings.Repeat("e", 30), strings.Repeat("m", 62)
	emit("#define %sa 1\n#define %sb 2\n", macro, macro)
	emit("int %sa=3,%sb=4;\n", external, external)
	emit("typedef int %sDeep;\n", strings.Repeat("*", 12))
	emit("typedef int (*%sMixed[1])(int);\n", strings.Repeat("*", 9))
	emit("int %svalue%s=1;\n", strings.Repeat("(", 63), strings.Repeat(")", 63))
	emit("enum E {\n")
	for i := 0; i < 1023; i++ {
		emit("E%d,\n", i)
	}
	emit("};\nstruct Wide {\n")
	for i := 0; i < 1023; i++ {
		emit("unsigned char m%d;\n", i)
	}
	emit("};\n%sint x;%s;\n", strings.Repeat("struct {", 63), strings.Repeat("} child;", 62)+"} root")
	emit("_Static_assert(sizeof(struct Wide)==1023 && sizeof(root)==sizeof(int) && E1022==1022,\"records\");\n")
	emit("%s\n", strings.Repeat(" ", 4095-len("int line;"))+"int line;")
	emit("_Static_assert(sizeof(\"%s\"\n\"%s\")==4096,\"literal\");\n", strings.Repeat("a", 2048), strings.Repeat("b", 2047))
	var names, decls, args []string
	for i := 0; i < 127; i++ {
		name := fmt.Sprintf("p%d", i)
		names = append(names, name)
		decls = append(decls, "unsigned char "+name)
		args = append(args, fmt.Sprint(i))
	}
	emit("#define LAST(%s) p126\n", strings.Join(names, ","))
	emit("int last(%s){return p126;}\n", strings.Join(decls, ","))
	emit("_Static_assert(LAST(%s)==126 && M0==0 && M4094==4094,\"macro arguments\");\n", strings.Join(args, ","))
	// The runtime comparison chain alone exceeds the SB1 flash budget.
	emit("#ifdef SMALL_FLASH\nenum {selector=1022};\n#else\nvolatile unsigned int selector=1022;\n#endif\n")
	emit("volatile unsigned char output;\nvoid main(void)%s\n", strings.Repeat("{", 127))
	for i := 0; i < 511; i++ {
		emit("typedef int local%d;\n", i)
	}
	emit("_Static_assert(sizeof(local510)==sizeof(int),\"block identifiers\");\n")
	emit("%sint %sa=5,%sb=6;\n", strings.Repeat("}", 126), internal, internal)
	emit("switch(selector){\n")
	for i := 0; i < 1022; i++ {
		emit("case %d:\n", i)
	}
	emit("default:output=0;break;\ncase 1022:\n")
	emit("output=%svalue%s==1 && DEEPEST && NESTED && \n", strings.Repeat("(", 63), strings.Repeat(")", 63))
	emit("%sa==5 && %sb==6 && %sa==3 && %sb==4 && %sa==1 && %sb==2 &&\n", internal, internal, external, external, macro, macro)
	emit("last(%s)==126;\n} }\n", strings.Join(args, ","))
	path := write("limits.c", b.String())
	for _, device := range []string{"efm8sb10f8g", "efm8lb12f32e", "efm8lb12f64e"} {
		t.Run(device, func(t *testing.T) {
			dev, err := target.Parse(device)
			if err != nil {
				t.Fatal(err)
			}
			var defines []string
			if device == "efm8sb10f8g" {
				defines = []string{"SMALL_FLASH"}
			}
			out, err := CompileFilesWithOptions([]string{path}, nil, defines, Options{Target: dev})
			if err != nil {
				t.Fatal(err)
			}
			m := imageMachine{t: t, out: out, cpu: *atomicCPU(out)}
			m.start()
			m.until("@halt")
			if got := m.read("output"); got != 1 {
				t.Fatalf("got %d, want 1", got)
			}
		})
	}
}

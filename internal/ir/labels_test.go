package ir

import (
	"strings"
	"testing"
)

func TestGoto(t *testing.T) {
	p := mustParseIR(t, `
		typedef unsigned char state;
		int result;
		void step(void) {
			goto state;
			result = 99;
			state: int n = 3;
			again:
			for (int i=0; i<5; ++i) {
				switch(i) {
				case 2: goto done;
				default: ++result;
				}
			}
			done: ;
			--n;
			if (n) goto again;
		}
		void main(void) {
			int done = 1;
			step();
			if (done) goto done;
			result = 0;
			done:
		}
	`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["result"] != 6 {
		t.Fatal(m.mem)
	}
}

func TestGotoDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{"void main(){done: ; {done: ;}}", "duplicate label"},
		{"void main(){return; goto missing;}", "undefined label"},
		{"void f(){end: ;} void main(){goto end;}", "undefined label"},
		{"void main(){goto if;}", "expected identifier"},
	} {
		if _, err := Parse([]byte(tc[0])); err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%q: got %v, want %q", tc[0], err, tc[1])
		}
	}
}

func TestThreadForwardJumps(t *testing.T) {
	f := Func{Code: []Inst{{Op: OpJz, Target: 2}, {Op: OpRet}}}
	for i := 2; i < 40; i++ {
		f.Code = append(f.Code, Inst{Op: OpJmp, Target: i + 1})
	}
	f.Code = append(f.Code, Inst{Op: OpJmp, Target: 0}, Inst{Op: OpJmp, Target: 41})
	f.threadJumps()
	if f.Code[0].Target != 40 || f.Code[1].Op != OpRet || f.Code[40].Target != 0 || f.Code[41].Target != 41 {
		t.Fatal(f.Code)
	}
}

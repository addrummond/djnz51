package ir

import (
	"strings"
	"testing"
)

func TestSwitchControl(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       uint64
	}{
		{"fallthrough", `switch(1){result=100; case 1: ++result; default: result+=2; case 3: result+=4;}`, 7},
		{"default in middle", `switch(9){case 1: ++result; default: result+=2; case 3: result+=4;}`, 6},
		{"no match", `switch(9){case 1: ++result;} result+=2;`, 2},
		{"label before declaration", `enum{A=1}; switch(2){case 1: case A+1: int k=5; result=k; default:}`, 5},
		{"promote byte", `unsigned char b=255; switch(b){case -1: ++result; break; case 255: result=2;}`, 2},
		{"widen signed case", `switch(4294967295UL){case -1: result=3;}`, 3},
		{"signed selector", `switch(-2){case 65534u: result=4;}`, 4},
		{"nested loop label", `switch(1){do{result+=4; case 1: ++result; break;}while(1); result+=2;}`, 3},
		{"goto into case", `goto inside; switch(2){case 1: inside: result=7; break; case 2: result=1;} ++result;`, 8},
		{"goto over switch", `switch(0){case 0: goto done;} switch(1){case 1: result=2;} done: ++result;`, 1},
		{"nested case at end", `switch(0){case 0: switch(2){case 1: ++result; case 2:}} result+=5;`, 5},
		{"unbraced", `switch(2) case 2: result=5;`, 5},
		{"switch and loop targets", `
			for(int i=0;i<4;++i){
				switch(i){
				case 0: continue;
				case 1:
					switch(i+1){case 2: result+=2; break; default:result=100;}
					result+=4;
					break;
				case 2: switch(i){default:continue;}
				default: for(;;){++result;break;} break;
				}
				result+=8;
			}`, 23},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMachine(mustParseIR(t, "int result; void main(){"+tc.body+"}"))
			if _, err := m.run("main"); err != nil {
				t.Fatal(err)
			}
			if got := m.mem["result"]; got != tc.want {
				t.Fatalf("got %d want %d", got, tc.want)
			}
		})
	}
}

func TestSwitchSingleEvaluation(t *testing.T) {
	m := newMachine(mustParseIR(t, `
	int count;
	int next(){++count;return count;}
	int f(){
		switch(next()){
		case 3: return 12;
		case 2: return 11;
		case 1: return 10;
		default: return 0;
		}
	}
	int result;
	void main(){result=f();switch(next()){}}
	`))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	if m.mem["count"] != 2 || m.mem["result"] != 10 {
		t.Fatalf("got %v", m.mem)
	}
}

func TestSwitchDiagnostics(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"case 0:;", "case outside switch"},
		{"default:;", "default outside switch"},
		{"switch(1){default:;default:;}", "duplicate default"},
		{"switch(1u){\ncase -1:;\ncase 0:;\ncase 65535u:;}", "duplicate case value (first on line 2)"},
		{"switch(1){case 1+1:; case 2:;}", "duplicate case"},
		{"switch(1){case 1:continue;}", "continue outside loop"},
		{"switch(1){case x:;}", "constant expression"},
		{"switch(main()){}", "void switch expression"},
	} {
		_, err := Parse([]byte("int x; void main(){" + tc.body + "}"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %s", tc.body, err, tc.want)
		}
	}
}

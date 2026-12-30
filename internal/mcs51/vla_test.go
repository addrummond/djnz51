package mcs51

import (
	"fmt"
	"github.com/addrummond/djnz51/internal/emu"
	"strings"
	"testing"
)

func TestVariableLengthArrays(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []byte
	}{
		{"once", `
 unsigned int n=sample+1;
 unsigned char a[n++];
 a[n-2]=sample;
 response=a[sizeof a-1]+sizeof(a)+n;
 `, []byte{3, 6, 24, 0}},
		{"matrix", `
 unsigned char n=(sample&7)+1;
 unsigned int m[2][n];
 m[0][n-1]=17;
 m[1][n-1]=23;
 unsigned char i=0;
 unsigned int row=sizeof m[i++];
 n=1;
 response=m[0][row/2-1]+m[1][row/2-1]+sizeof m+row+i;
 `, []byte{47, 53, 89, 89}},
		{"type", `
 unsigned int n=sample+1;
 unsigned int bytes=sizeof(unsigned int[n++]);
 response=bytes+n;
 `, []byte{4, 7, 25, 1}},
		{"small", `
 unsigned char n=(sample&7)+1;
 unsigned char a[n], b[(sample&15)+1];
 a[sizeof a-1]=13;
 b[sizeof b-1]=7;
 response=a[sizeof a-1]+b[sizeof b-1]+sizeof a+sizeof b;
 `, []byte{22, 24, 36, 44}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := `volatile unsigned char command,sample,response;
 void main(void){for(;;){
 if(command==3)for(;;){}
 ` + tc.body + `}}`
			out, err := Compile([]byte(src), false)
			if err != nil {
				t.Fatal(err)
			}
			runStorage(t, src, out, []byte{0, 1, 7, 255}, tc.want)
		})
	}
}

func TestArrayParameterShape(t *testing.T) {
	const src = `
 volatile unsigned char command,sample,response;
 unsigned char read(unsigned char n, unsigned char a[*][*]);
 unsigned char last(unsigned char n, unsigned char row[n]) {return row[n-1];}
 unsigned char read(unsigned char n, unsigned char a[2][n]){
    n=0;
    a[1][sizeof a[0]-1]=13;
    return last(sizeof a[0],a[0])+a[1][sizeof a[1]-1]+sizeof a+sizeof a[1];
 }
 void main(void){for(;;){
 if(command==3)for(;;){}
 unsigned char n=(sample&7)+1;
 unsigned char a[2][n];
 a[0][n-1]=7;
 response=read(n,a);
 }}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 7, 255}, []byte{23, 24, 30, 30})
}

func TestVLATrap(t *testing.T) {
	for _, bound := range []string{"command-3", "command-4", "command+254U", "command+65534UL", "command+253U][256"} {
		src := `volatile unsigned char command,response;
 void main(void){unsigned char a[` + bound + `];response=sizeof a;for(;;){}}`
		out, err := Compile([]byte(src), false)
		if err != nil {
			t.Fatal(err)
		}
		traps := map[uint16]bool{}
		for _, line := range strings.Split(out.Listing, "\n") {
			if strings.Contains(line, "Trap: invalid variable-length array bound") {
				var addr uint16
				if _, err := fmt.Sscanf(line, "%x", &addr); err != nil {
					t.Fatal(err)
				}
				traps[addr] = true
			}
		}
		var cpu emu.CPU
		cpu.Reset()
		for addr, v := range out.Image {
			cpu.Code[addr] = v
		}
		for j := 0; j < 2000 && !traps[cpu.PC]; j++ {
			if int(cpu.PC) == out.Map.Code["main"] {
				cpu.IRAM[out.Map.Data["command"]] = 3
			}
			if err := cpu.Step(); err != nil {
				t.Fatal(err)
			}
		}
		if !traps[cpu.PC] {
			t.Fatalf("bound %s did not trap\n%s", bound, out.Listing)
		}
	}
}

func TestIncompleteVariableRows(t *testing.T) {
	checkComposition(t, `
 int read(int n,int (*p)[][n]){return (*p)[1][n-1]+sizeof (*p)[0];}
 `, `
 int n=i+1;
 int a[2][n];
 typedef int Rows[][n++];
 Rows *p=&a;
 int (*q)[][n-1]=p;
 (*q)[1][i]=30;
 response=read(n-1,p)+n+sizeof (*p)[1];
 `, []byte{36, 41, 46, 51})
}

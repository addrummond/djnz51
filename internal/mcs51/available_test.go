package mcs51

import (
	"strings"
	"testing"
)

func TestForwardAcrossConditionalCall(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char input,flag,side;
 volatile unsigned result;
 unsigned buf[600];
 void helper(void){side++;}
 void main(void){
  unsigned i=input;
  buf[i+300]=input+1;
  if(flag) helper();
  result=buf[i+300];
 }`)
	if strings.Contains(m.out.Listing, "MOVXA@DPTR") {
		t.Fatal("unexpected XDATA reload", m.out.Listing)
	}
	for _, n := range []uint64{0, 1, 127, 255} {
		for flag := range uint64(2) {
			m.start()
			m.write("input", n)
			m.write("flag", flag)
			m.until("@halt")
			if m.read("result") != n+1 || m.read("side") != flag {
				t.Fatalf("input %d flag %d", n, flag)
			}
		}
	}
}

func TestReachingArrayWrites(t *testing.T) {
	m := deviceMachine(t, "efm8ub2", `
 volatile unsigned char input,flag;
 volatile unsigned result;
 unsigned buf[600];
 void overwrite(void){buf[301]=77;}
 void relay(void){overwrite();}
 void main(void){
  unsigned i=input;
  buf[i+300]=input+1;
  if(flag==1) relay();
  if(flag==2) i=0;
  result=buf[i+300];
 }`)
	for _, n := range []uint64{0, 1, 127, 255} {
		for flag := range uint64(3) {
			m.start()
			m.write("input", n)
			m.write("flag", flag)
			m.until("@halt")
			want := n + 1
			if flag == 1 && n == 1 {
				want = 77
			}
			if flag == 2 && n != 0 {
				want = 0
			}
			if got := m.read("result"); got != want {
				t.Fatalf("input %d flag %d got %d want %d", n, flag, got, want)
			}
		}
	}
}

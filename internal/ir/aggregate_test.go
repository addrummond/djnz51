package ir

import (
	"bytes"
	"testing"
)

func TestArrayShapes(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 unsigned int grid[][3]={{1,2},[2][1]=0x4321U,17};
 unsigned char cube[2][2][2]={0,1,2,3,{4,5,6,7}};
 static_assert(sizeof(grid)==18 && sizeof(grid[0])==6);
 static_assert(sizeof(cube[0][0])==2 && sizeof(cube[1][0][0])==1);
 static_assert(sizeof(int[2][3][4])==48);
 int i,j,k;
 unsigned int result,other;
 unsigned int sum(unsigned int *row){return row[0]+row[1]+row[2];}
 void main(){
   unsigned int m[][2]={{3,4},{5}};
   static unsigned int b[2][2]={[0][1]=11,[1]={12,13}};
   result=sizeof(cube[i++]);
   i+=1;
   result+=cube[i++][j++][k++];
   result+=sum(grid[i])+m[1][0]+m[1][1]+b[0][1]+b[1][0];
   other=grid[1][0]+grid[0][2];
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 4+4+0x4321+17+5+11+12 || m.mem["other"] != 0 || m.mem["i"] != 2 || m.mem["j"] != 1 || m.mem["k"] != 1 {
		t.Fatal(m.mem, err)
	}
}

func TestRecordArrayLayout(t *testing.T) {
	prog := mustParseIR(t, `
 typedef struct { unsigned char channel; signed int delta; } Reading;
 struct Slot { unsigned char flags; Reading last; unsigned __int24 count; };
 struct Slot slots[][2] = {
   [0][1]={3,{4,-2},0x123456UL},
   [1][0].last.delta=17,
   [1][1].count=0xabcdefUL
 };
 static_assert(sizeof(slots)==28 && sizeof(slots[1])==14 && sizeof(slots[1][0])==7);
 unsigned long result;
 unsigned int i;
 void main(){
   Reading local[2]={{1,-8},{.delta=7}};
   slots[i++][1].last.delta += local[1].delta;
   slots[i][0].last.channel=local[0].channel;
   result=slots[0][1].last.delta + slots[i][0].last.channel + slots[i][1].count;
 }`)
	want := []byte{0, 0, 0, 0, 0, 0, 0, 3, 4, 254, 255, 86, 52, 18, 0, 0, 17, 0, 0, 0, 0, 0, 0, 0, 0, 239, 205, 171}
	if !bytes.Equal(prog.Initial["slots"], want) {
		t.Fatal(prog.Initial)
	}
	m := newMachine(prog)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 0xabcdef+6 || m.mem["i"] != 1 {
		t.Fatal(m.mem, err)
	}
}

func TestAggregateDiagnostics(t *testing.T) {
	for _, src := range []string{
		"int a[256][129];", "int a[2][0];", "int a[2][];", "static int a[];", "void f(void){int a[];}", "int a[];int n=sizeof a;", "int a[1][2]={{1,2,3}};",
		"int a[2][2]={[0][2]=1};", "int a[2][2]; int f(){return a[0];}",
		"struct S a[2]={{.bad=2}};", "struct S a[2];int f(){return a[1].bad;}",
		"struct S a[2];void f(struct S *s){} void g(){f(&a);}",
	} {
		if _, err := Parse([]byte("struct S {int value;}; " + src + " void main(void){}")); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	if _, err := ParseUnits(pair("extern int g[2][3]; void main(){g[0][0]=1;}", "int g[3][2];")); err == nil {
		t.Error("accepted conflicting dimensions")
	}
}

func TestConstRecordsAndOmittedRows(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef struct {int x; unsigned y;} Pair;
 static const Pair pairs[]={{1,2},[3]={}};
 static_assert(sizeof(pairs)==16);
 const int matrix[][2]={{3,4},{},{}};
 static_assert(sizeof(matrix)==12);
 int result;
 void main(void){
  static const Pair data[2]={{5},{.y=6}};
  result=pairs[0].y+pairs[3].x+matrix[0][0]+matrix[1][0]+data[0].x+data[1].y;
 }`))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 16 {
		t.Fatal(m.mem, err)
	}
	for _, body := range []string{"a[0].x=1;", "++a[1].x;", "a[1].x++;", "int z=(a[0].x=1);"} {
		if _, err := Parse([]byte("struct S{int x;}; const struct S a[2]={{1},{2}};void main(void){" + body + "}")); err == nil {
			t.Error(body)
		}
	}
}

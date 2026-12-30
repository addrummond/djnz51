package ir

import "testing"

func TestCompoundLiteralPostfix(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef struct { unsigned char n; unsigned int v; } Pair;
 int calls, sum, changed, selected, side;
 unsigned int next(void){ return ++calls; }
 void main(void) {
   for (int i=0; i<3; ++i) {
     sum += ((Pair){ .v=next(), .n=7 }).v;
     sum += (unsigned char[4]){[2]=i, [0]=99}[2];
   }
   changed = ((unsigned char){255} += 2) + ++(int){3};
   selected = (Pair){.n=calls ? 1 : 2}.n ? (int){9} : next();
   side = (int){next()}++;
 }
 `))
	if _, err := m.run("main"); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]uint64{"calls": 4, "sum": 9, "changed": 5, "selected": 9, "side": 4} {
		if m.mem[key] != want {
			t.Errorf("%s=%d want %d", key, m.mem[key], want)
		}
	}
}

func TestCompoundLiteralStorage(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 unsigned int sum;
 unsigned int add(unsigned int *p){p[1]+=p[0];return p[1];}
 int bump(int *p){return ++*p;}
 void main(void){
   unsigned char *a = (unsigned char[]){4,5,6};
   unsigned char *b = &(unsigned char){8};
   a[1]+=2;
   *b=3;
   sum=add((unsigned int[]){300,12});
   sum+=bump(&(int){3});
   sum+=a[1]+*b;
 }
 `))
	if _, err := m.run("main"); err != nil || m.mem["sum"] != 326 {
		t.Fatal(m.mem, err)
	}
}

func TestCompoundLiteralSize(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 struct Pair {unsigned char x; unsigned int y;};
 static_assert(sizeof((struct Pair){1, 2})==3);
 static_assert(sizeof((int[]){1,2,3})==6);
 static_assert(sizeof((struct Pair){.y=2}.y)==2);
 static_assert(sizeof((int[][2]){{1,2},{3,4}}[1])==4);
 int count,result;
 void main(){
   result=sizeof (struct Pair){.x=count++}.x;
   result+=sizeof((int){count++});
 }
 `))
	if _, err := m.run("main"); err != nil || m.mem["count"] != 0 || m.mem["result"] != 3 {
		t.Fatal(m.mem, err)
	}
}

func TestInvalidCompoundLiterals(t *testing.T) {
	for _, body := range []string{
		"result=(void){1};", "result=(int){1,2};", "result=(int[]){1,2};",
		"result=(const int){1}++;", "++(const int){2};",
		"result=(struct S){.x=1}.y;", "result=(int[1]){1,2}[0];",
		"result=get((const int[]){1,2});", "result=get((int[2][2]){{1,2},{3,4}});",
	} {
		if _, err := Parse([]byte("struct S {int x;}; int get(int *p){return *p;} int result;void main(){" + body + "}")); err == nil {
			t.Errorf("accepted %q", body)
		}
	}
}

func TestRowPointerArguments(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 int a[2][2]={{1,2},{3,4}};
 unsigned char b[2][3]={{1,2,3},{4,5,6}};
 const unsigned char table[][2]={{1,2},{3,4}};
 int result;
 int second(const unsigned char *row){return row[1];}
 int sum(int *row){return row[0]+row[1];}
 int read(int *v){return *v;}
 void main(){
   unsigned char i=1;
   unsigned char *p=b[i];
   result=sum(a[i])+read(&a[0][1])+p[1];
   result+=sum((int[][2]){{7,8},{9,10}}[i])+second(table[i]);
 }
 `))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 37 {
		t.Fatal(m.mem, err)
	}
}

package ir

import (
	"strings"
	"testing"
)

func TestCallbackFlow(t *testing.T) {
	const head = `typedef unsigned (*Op)(unsigned);
 unsigned apply(Op f,unsigned n);
 `
	prog, err := ParseUnits(pair(head+`
 static unsigned inc(unsigned n){return n+1;}
 static unsigned twice(unsigned n){return n*2;}
 static Op saved=&inc;
 unsigned result;
 void main(){
 Op f=saved;
 result=apply(f,7);
 f=twice;
 result+=apply(f,11);
 saved=0;
 if(!saved) result++;
 saved=f;
 if(saved && saved==twice) result+=saved(3);
 }`, head+`
 unsigned forward(unsigned (*op)(unsigned),unsigned n){return (*op)(n);}
 unsigned apply(Op f,unsigned n){return forward(f,n);}
 `))
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(prog)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 37 {
		t.Fatal(err, m.mem)
	}
}

func TestCallbackDiagnostics(t *testing.T) {
	for _, tc := range [][2]string{
		{"void isr(){hook();}void main(){hook=a;hook();}", "shared"},
		{"void isr(){}void main(){hook=isr;hook();}", "interrupt handler"},
		{"void main(){hook();}", "no known callback"},
		{"void main(){hook=1;}", "callback"},
		{"void main(){hook++;}", "callback"},
		{"void main(){hook=a; unsigned *p=&hook;}", "callback"},
		{"int bad(){return 1;}void main(){hook=bad;}", "incompatible callback"},
		{"void bad(unsigned n){}void main(){hook=bad;}", "callback"},
		{"void main(){void (*const f)(void)=a;f=a;}", "callback"},
		{"void main(){const Op f=a;Op *p=&f;}", "callback"},
		{"void main(){Op f=a;Op *p=&f;p();}", "callback"},
		{"void main(){Op f=a;(*f)++;}", "callback"},
	} {
		var irq map[int]string
		if strings.Contains(tc[0], "isr") {
			irq = map[int]string{1: "isr"}
		}
		_, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte("typedef void (*Op)(void);void a(){}Op hook;" + tc[0])}}, irq)
		if err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%s: got %v, want %s", tc[0], err, tc[1])
		}
	}
}

func TestCallbackDisjointOwners(t *testing.T) {
	p, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(`
 typedef void (*Action)(void);
 void a(){} void b(){}
 Action x=a;
 Action y=b;
 void dead(){x=b;}
 void main(){x();}
 void tick(){y();}
 `)}}, map[int]string{1: "tick"})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range p.Funcs {
		if f.Name == "dead" || strings.HasPrefix(f.Name, "callback.") {
			t.Fatal(f.Name)
		}
	}
}

func TestCallbackInstallsCallback(t *testing.T) {
	m := newMachine(mustParseIR(t, `
 typedef unsigned char (*Step)(unsigned char);
 Step active;
 unsigned char add(unsigned char x){return x+3;}
 unsigned char sub(unsigned char x){return x-3;}
 const Step steps[]={add,sub};
 unsigned char start(unsigned char x){active=steps[x&1];return x;}
 static_assert(sizeof(Step)==2);
 static_assert(sizeof(active)==2);
 static_assert(sizeof(steps)==4);
 static_assert(sizeof(steps[0])==2);
 static_assert(sizeof(steps[0](1))==1);
 unsigned result;
 void main(){
 active=start;
 result=active(1);
 result+=active(7);
 }
 `))
	if _, err := m.run("main"); err != nil || m.mem["result"] != 5 {
		t.Fatal(err, m.mem)
	}
}

func TestCallbackMultipleTargets(t *testing.T) {
	const header = `
 typedef void (*Op)(void);
 void a(){}
 void b(){}
 Op x,y;
 int n;
 `
	for _, tc := range [][2]string{
		{"void tick(){y=b;y();}void main(){x=n?a:tick;x();}", "interrupt handler"},
		{"void missing();void main(){x=n?a:missing;x();}", "unresolved call"},
	} {
		var irq map[int]string
		if strings.Contains(tc[0], "tick") {
			irq = map[int]string{1: "tick"}
		}
		_, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(header + tc[0])}}, irq)
		if err == nil || !strings.Contains(err.Error(), tc[1]) {
			t.Errorf("%s: got %v, want %s", tc[0], err, tc[1])
		}
	}
}

func TestCallbackSharedTarget(t *testing.T) {
	p, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(`
 typedef void (*Op)(void);
 volatile unsigned char count;
 void a(){count++;} void b(){count+=10;}
 Op x,y;
 int n;
 void tick(){y=n?b:a;y();} void main(){x=a;x();}
 `)}}, map[int]string{1: "tick"})
	if err != nil {
		t.Fatal(err)
	}
	m := newMachine(p)
	for _, fn := range []string{"main", "tick"} {
		if _, err := m.run(fn); err != nil {
			t.Fatal(err)
		}
	}
	if m.mem["count"] != 2 {
		t.Fatal(m.mem)
	}
}

func TestCallbackSiteTargets(t *testing.T) {
	const head = `typedef void (*Op)(void);int x,y;
 void a(void){x++;} void b(void){y++;}`
	for name, body := range map[string]string{
		"table": `const Op ops[]={a,b};void main(void){ops[0]();}void tick(void){ops[1]();}`,
		"member": `struct S{Op f;};const struct S left={a},right={b};
 void main(void){left.f();}void tick(void){right.f();}`,
		"overwrite": `void main(void){Op f=b;f=a;f();}void tick(void){b();}`,
	} {
		t.Run(name, func(t *testing.T) {
			p, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(head + body)}}, map[int]string{1: "tick"})
			if err != nil {
				t.Fatal(err)
			}
			for _, fn := range p.Funcs {
				if strings.HasPrefix(fn.Name, "callback.") {
					t.Fatal("unexpected dispatcher", fn.Name)
				}
			}
			m := newMachine(p)
			for _, entry := range []string{"main", "tick"} {
				if _, err := m.run(entry); err != nil {
					t.Fatal(err)
				}
			}
			if m.mem["x"] != 1 || m.mem["y"] != 1 {
				t.Fatal(m.mem)
			}
		})
	}
}

func TestCallbackSelectorInvalidation(t *testing.T) {
	const head = `typedef int (*Op)(void);
 int a(void){return 17;}int b(void){return 25;}
 volatile int flag;int result;`
	for name, body := range map[string]string{
		"sequence":           `Op f=a;result=f();f=b;result+=f();`,
		"join":               `Op f=a;if(flag)f=b;result=f();`,
		"alias":              `Op f=a;Op *p=&f;if(flag)*p=b;result=f();`,
		"dynamicTable":       `static const Op ops[]={a,b};result=ops[flag]();`,
		"constantAndDynamic": `static const Op ops[]={a,b};result=ops[0]()+ops[flag]()-17;`,
		"byteCopy": `Op src=flag?b:a,dst=a;unsigned char *p=(unsigned char*)&src,*q=(unsigned char*)&dst;
 q[0]=p[0];q[1]=p[1];result=dst();`,
	} {
		t.Run(name, func(t *testing.T) {
			p := mustParseIR(t, head+"void main(void){"+body+"}")
			for flag, want := range []uint64{17, 25} {
				m := newMachine(p)
				m.mem["flag"] = uint64(flag)
				if name == "sequence" {
					want = 42
				}
				if _, err := m.run("main"); err != nil || m.mem["result"] != want {
					t.Fatalf("flag %d: got %d want %d: %v", flag, m.mem["result"], want, err)
				}
			}
		})
	}
}

func TestUninstalledHook(t *testing.T) {
	p := mustParseIR(t, `void (*hook)(void);int result; void main(void){ if(hook)hook();result=42;}`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 42 {
		t.Fatal(err, m.mem)
	}
}

func TestCallbackAfterRelocatedGuard(t *testing.T) {
	p := mustParseIR(t, `int value, result;
 struct Config { int *enabled; void (*fn)(void); };
 void run(void) { result=42; }
 const struct Config cfg={&value,run};
 void main(void){if(cfg.enabled)cfg.fn();}`)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 42 {
		t.Fatal(err, m.mem)
	}
}

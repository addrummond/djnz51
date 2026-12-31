package ir

import "testing"

func TestFoldFields(t *testing.T) {
	const src = `
 typedef struct { unsigned char count, mode; } Config;
 Config cfg={0,7}, other={0,9};
 Config *saved;
 volatile unsigned char out;
 void read_config(Config *p){saved=p; p->count++; out=p->mode;}
 void forward(Config *p){read_config(p);}
 `
	for _, tc := range []struct {
		name, body string
		want       Operation
	}{
		{"same value", "cfg.mode=7; forward(&cfg);", OpConst},
		{"different value", "cfg.mode=0; forward(&cfg);", OpLoad},
		{"unknown alias", "saved=&cfg; saved->mode=out; forward(&cfg);", OpLoad},
		{"two callers", "forward(&cfg); read_config(&other);", OpIndLoad},
		{"two definitions", "Config *p=&cfg; if(out)p=&other; forward(p);", OpIndLoad},
		{"indirect assembly", `__asm__("MOV @R0,A" ::: "r0","a"); forward(&cfg);`, OpIndLoad},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mustParseIR(t, src+"void main(void){"+tc.body+"}")
			q, err := p.FoldFields()
			if err != nil {
				t.Fatal(err)
			}
			check := func(p *Program, want Operation) {
				t.Helper()
				for _, f := range p.Funcs {
					if f.Name != "read_config" {
						continue
					}
					defs := f.TempDefinitions()
					count := false
					for _, i := range f.Code {
						if i.Op == OpStore && i.Name == "cfg.count" {
							count = true
						}
						if i.Op == OpStore && i.Name == "out" {
							got := f.Code[defs[i.X]]
							if got.Op != want || want == OpConst && got.Value != 7 || want == OpLoad && got.Name != "cfg.mode" {
								t.Fatalf("expected %v for mode, got %+v", want, got)
							}
							if want != OpIndLoad && !count {
								t.Fatal("missing direct count update")
							}
							return
						}
					}
				}
				t.Fatal("missing output")
			}
			check(p, OpIndLoad)
			check(q, tc.want)
		})
	}
}

func TestPreserveFieldReads(t *testing.T) {
	for _, src := range []string{
		`struct S {unsigned char mode;} cfg; [[djnz51::interrupt(1)]] void tick(void){cfg.mode=1;}`,
		`struct S {volatile unsigned char mode;} cfg;`,
		`union S {unsigned char mode,other;} cfg;`,
	} {
		p := mustParseIR(t, src+`volatile unsigned char out; void main(void){out=cfg.mode;}`)
		if q, err := p.FoldFields(); err != nil || q != p {
			t.Fatalf("unexpected rewrite of %s: %v", src, err)
		}
	}
}

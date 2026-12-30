package ir

import "testing"

func TestPeripheralAttributes(t *testing.T) {
	p := mustParseIR(t, `
		typedef unsigned char uint8_t;
		typedef unsigned int uint16_t;
		enum { BASE = 0x88, PIN = 2 };
		[[djnz51::sfr(BASE + 8)]] volatile uint8_t P1;
		[[djnz51::sfr(0xbd)]] const volatile uint16_t ADC;
		[[djnz51::sbit(P1, PIN)]] volatile bool led;
		[[djnz51::sbit(BASE + 8, 2)]] volatile bool alias;
		[[djnz51::interrupt(PIN + 1)]] void tick(void) { led = ADC; }
		void main(void) { P1 = alias; }
	`)
	if p.Registers["led"].Address != 0x92 || p.Registers["alias"] != p.Registers["led"] ||
		p.Registers["ADC"].Type != Uint || p.Interrupts[3] != "tick" {
		t.Fatal(p.Registers, p.Interrupts)
	}
}

func TestPeripheralDiagnostics(t *testing.T) {
	for _, src := range []string{
		"sfr P=0x90;", "sfr16 ADC=0xbd;", "sbit led=0x92;", "void tick(void) interrupt 1 {}",
		"[[djnz51::sfr(0x90)]] unsigned char P;",
		"[[djnz51::sfr(0x90)]] volatile bool P;",
		"[[djnz51::sfr(0x90)]] volatile signed int P;",
		"[[djnz51::sfr(0x90)]] volatile unsigned char P=0;",
		"[[djnz51::sfr(0x90)]] volatile unsigned char P[2];",
		"[[djnz51::sfr(0x90)]] const volatile unsigned char P; void f(void){P=1;}",
		"[[djnz51::sbit(0x90, 1)]] volatile unsigned char b;",
		"[[djnz51::sbit(0x91, 1)]] volatile bool b;",
		"[[djnz51::sbit(0x90, -1)]] volatile bool b;",
		"[[djnz51::sbit(0x90, 1)]] const volatile bool b; void f(void){b=1;}",
		"[[djnz51::sfr(0x90)]] volatile unsigned int W; [[djnz51::sbit(W, 1)]] volatile bool b;",
		"[[djnz51::interrupt(1)]] int x;",
		"[[djnz51::interrupt(1)]] void f(void);",
		"[[djnz51::interrupt(1)]] static void f(void){}",
		"[[djnz51::interrupt(1)]] void f(int x){}",
		"[[djnz51::interrupt(1)]] int f(void){return 0;}",
		"void f(void){} void g(int x){x ? f() : 0;}",
	} {
		if _, err := Parse([]byte(src + " void main(void){}")); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
}

func TestMixedInterruptBindings(t *testing.T) {
	src := "[[djnz51::interrupt(1)]] void tick(void){} void pulse(void){} void main(void){}"
	if _, err := ParseUnitsWithInterrupts([]Unit{{Source: []byte(src)}}, map[int]string{0: "pulse"}); err == nil {
		t.Fatal("accepted -irq and firmware-managed interrupts together")
	}
}

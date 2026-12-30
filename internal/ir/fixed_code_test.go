package ir

import "testing"

func TestFixedCodeAcrossUnits(t *testing.T) {
	const header = `[[djnz51::code_at(0x700+1)]] extern const unsigned char key[4];`
	p, err := ParseUnits(pair(header+`unsigned read(void); volatile unsigned result; void main(){ result=read()+key[2]; }`, header+`unsigned read(void){return key[0];}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.FixedCode) != 1 || p.FixedCode["key"] != (CodeRange{0x701, 4}) {
		t.Fatal(p.FixedCode)
	}
}

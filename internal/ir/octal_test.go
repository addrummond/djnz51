package ir

import "testing"

func TestOctalIntegerTypes(t *testing.T) {
	mustParseIR(t, `
 static_assert(010==8 && 0777u==511);
 static_assert(sizeof(0177777)==2 && 0177777==65535U);
 static_assert(sizeof(0200000)==4 && 0200000==65536L);
 static_assert(037777777777==4294967295UL);
 static_assert(010L==8 && sizeof(010L)==4);
 void main(void){}`)
}

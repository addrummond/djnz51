package ir

import (
	"strings"
	"testing"
)

func TestWideEnumMembers(t *testing.T) {
	mustParseIR(t, `
 enum Boundary { SMALL=3UL, LAST_INT=32767, NEXT, DURING=sizeof(NEXT), SMALL_DURING=sizeof(SMALL) };
 static_assert(DURING == 3 && SMALL_DURING == 2);
 static_assert(sizeof(enum Boundary) == 2 && NEXT == 32768U);
 static_assert(_Generic(SMALL, unsigned int: 1, default: 0));
 enum Beyond { WORD=65535U, EXT, WAS_UNSIGNED=(EXT > -1) };
 static_assert(EXT == 65536L && WAS_UNSIGNED == 0 && sizeof(EXT) == 3);
 enum Mixed { BELOW=-1, WIDE=65535U };
 static_assert(BELOW < 0 && WIDE == 65535L && sizeof(BELOW) == 3);
 enum Longer { HIGH=0xffffffUL, LARGER };
 static_assert(LARGER == 0x1000000UL && sizeof(HIGH) == 4);
 enum ChipVendor { VENDOR_A=0x03eb0000, VENDOR_B=0x10c40000 };
 enum Chip { PART_A=VENDOR_A | 1, PART_B=VENDOR_B | 0xff };
 static_assert(PART_A == 0x03eb0001UL && PART_B == 0x10c400ffUL);
 enum Largest { TOP32=0xffffffffUL, AFTER32, TOP64=~0ULL };
 static_assert(AFTER32==0x100000000ULL && TOP64==18446744073709551615ULL);
 static_assert(sizeof(enum Largest)==8 && _Generic(TOP32, unsigned long long: 1, default: 0));
 enum Min { LOWEST=-9223372036854775807LL-1, AFTER_LOWEST, ALSO_BIG=0xffffffffUL };
 static_assert(AFTER_LOWEST==-9223372036854775807LL && ALSO_BIG>0 && sizeof(enum Min)==8);
 void main(void) {}
 `)
}

func TestEnumFixedType(t *testing.T) {
	p := mustParseIR(t, `
 typedef unsigned long word;
 enum Forward : word;
 static_assert(sizeof(enum Forward)==4);
 enum Forward : const unsigned long { FIRST=sizeof(enum Forward), SECOND };
 enum Forward : word { FIRST=4, SECOND=5 };
 enum Forward : word;
 static_assert(FIRST==4 && SECOND==5 && _Generic(SECOND, unsigned long: 1, default: 0));
 enum : unsigned short { MASK=65535, WRAP=MASK+1 };
 static_assert(WRAP==0 && _Generic(MASK, unsigned short: 1, default: 0));
 enum : char { LETTER=65 };
 static_assert(_Generic(LETTER, char: 1, default: 0));
 enum Flag : bool { DISABLED, ENABLED };
 static_assert(_Generic(DISABLED, bool: 1, default: 0));
 enum Flag flag;
 enum Ordinary { X, Y=~0U };
 enum Ordinary { X=X, Y=Y };
 typedef enum : signed char { NEG=-1, ZERO, ONE } Small;
 static_assert(sizeof(NEG)==1 && ZERO==0 && ONE==1);
 Small tiny;
 enum Forward large;
 int result;
 void main(){
 enum Forward : signed char { FIRST=-2 };
 static_assert(sizeof(enum Forward)==1 && FIRST<0);
 flag=17; tiny=NEG; large=SECOND;
 result=flag+tiny+large+FIRST;
 }
 `)
	m := newMachine(p)
	if _, err := m.run("main"); err != nil || m.mem["result"] != 3 {
		t.Fatalf("fixed enum result %v, %v", m.mem, err)
	}
}

func TestEnumConstraints(t *testing.T) {
	for _, tc := range []struct{ decl, want string }{
		{"enum { N=-1, U=~0ULL };", "no integer type"},
		{"enum { A=9223372036854775807LL, B };", "no wider"},
		{"enum { A=~0ULL, B };", "exceeds unsigned long long"},
		{"enum : unsigned char { A=255, B };", "outside underlying"},
		{"enum : signed char { A=-129 };", "outside underlying"},
		{"enum : unsigned long long { A=-1 };", "outside underlying"},
		{"enum : long long { A=~0ULL };", "outside underlying"},
		{"enum : bool { A=2 };", "outside underlying"},
		{"enum E : float { A };", "expected integer underlying"},
		{"typedef unsigned *P; enum E : P { A };", "expected integer underlying"},
		{"typedef enum { RED } Color; enum E : Color { BLUE };", "expected integer underlying"},
		{"enum F : unsigned short; enum F : unsigned int { A };", "conflicting underlying"},
		{"enum F : int; enum F { A };", "conflicting underlying"},
		{"enum F { A }; enum F : int;", "conflicting underlying"},
		{"enum F : unsigned char object;", "stand alone"},
		{"enum F { A=sizeof(enum F) };", "incomplete enum"},
		{"enum F { A }; enum F { A=1 };", "duplicate tag"},
	} {
		_, err := Parse([]byte(tc.decl + " void main(){}"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %s", tc.decl, err, tc.want)
		}
	}
}

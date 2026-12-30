package mcs51

import (
	"github.com/addrummond/djnz51/internal/ir"
	"strings"
	"testing"
)

func TestStoredPointerPlacement(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char buf[3];
	unsigned char *next;
	void init(){ next=buf+1; }
	void main(){
		while(1){
			if(command==3){while(1){}}
			init();
			*next++=sample;
			*next=5;
			--next;
			response=*next+next[1];
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, space := range []string{"DATA", "IDATA", "XDATA"} {
		out, err := compilePlaced(p, false, map[string]string{"buf": space})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out.Listing, ".internal") || strings.Contains(out.Listing, " MOVC\n") || strings.Contains(out.Listing, "MOVXA@DPTR") != (space == "XDATA") {
			t.Fatal(out.Listing)
		}
		runStorage(t, src, out, []byte{0, 90, 251, 255}, []byte{5, 95, 0, 4})
	}
}

func TestStoredPointerFallback(t *testing.T) {
	const src = `
	unsigned char buf[3];
	unsigned char *unknown;
	unsigned char *next;
	volatile unsigned char input, response;
	void main(){
		next=buf;
		if(input){++unknown;next=unknown;}
		response=*next;
	}`
	out, err := Compile([]byte(src), false)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"MOVA@R0", "MOVXA@DPTR", " MOVC\n"} {
		if !strings.Contains(out.Listing, op) {
			t.Fatal(out.Listing)
		}
	}
}

func TestStoredPointerThreeRegions(t *testing.T) {
	const src = `
	volatile unsigned char command, sample, response;
	unsigned char small[2], large[2];
	static const unsigned char text[]={7,8,9};
	const unsigned char *p;
	void main(){
		while(1){
			if(command==3){while(1){}}
			small[1]=12;
			large[1]=42;
			p=small;
			if(sample==1)p=large;
			if(sample==2)p=text;
			response=p[1];
		}
	}`
	p, err := ir.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	out, err := compilePlaced(p, false, map[string]string{"small": "DATA", "large": "XDATA"})
	if err != nil {
		t.Fatal(err)
	}
	runStorage(t, src, out, []byte{0, 1, 2, 255}, []byte{12, 42, 8, 12})
}

func TestCodePointerArguments(t *testing.T) {
	// The two tables need more than a byte of offsets. Read through
	// the shared loop past a page boundary, without RAM dispatch.
	src := `volatile unsigned char value;
    void scan(const char *p){while(*p) value+=*p++;}
    void main(void){scan("` + strings.Repeat("a", 160) + `"); scan("` + strings.Repeat("b", 130) + `");}`
	for _, dev := range []string{"efm8sb10f8g", "efm8bb31f64g"} {
		m := deviceMachine(t, dev, src)
		l := m.out.Listing
		if m.out.Map.FunctionBytes["scan"] == 0 || m.out.Map.FunctionBytes["scan.base1"] != 0 {
			t.Fatal(dev, "expected one shared scanner")
		}
		if !strings.Contains(l, " MOVC\n") || strings.Contains(l, ".internal") ||
			strings.Contains(l, ".external") || strings.Contains(l, "MOVXA@DPTR") {
			t.Fatal(dev, l[:min(1100, len(l))])
		}
		m.start()
		m.until("@halt")
		if got := m.read("value"); got != (160*97+130*98)%256 {
			t.Fatal(dev, got)
		}
	}
}

func TestForwardedPointerSpaces(t *testing.T) {
	const src = `volatile unsigned char input, value;
    char ram[2];
    [[djnz51::xdata]] char external[2];
    const char *stored;
    void read(const char *s){ value = s[1]; }
    void relay(const char *p){ read(p); }
    void main(void){
        ram[1]=11; external[1]=22;
        stored="xA";
        if(input==1) stored="yB";
        EXTRA
        relay(stored);
    }`
	for _, mixed := range []bool{false, true} {
		extra := ""
		want := []uint64{65, 66}
		if mixed {
			extra = "if(input==2) stored=ram; if(input==3) stored=external;"
			want = append(want, 11, 22)
		}
		m := deviceMachine(t, "efm8sb10f8g", strings.Replace(src, "EXTRA", extra, 1))
		if !strings.Contains(m.out.Listing, " MOVC\n") || strings.Contains(m.out.Listing, "MOVXA@DPTR") != mixed {
			t.Fatal(m.out.Listing)
		}
		for j, v := range want {
			m.start()
			m.write("input", uint64(j))
			m.until("@halt")
			if got := m.read("value"); got != v {
				t.Fatal(mixed, j, got, v)
			}
		}
	}
}

package listing

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/ihex"
	"github.com/addrummond/djnz51/internal/ir"
	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/target"
)

const loopExample = `volatile unsigned char a[32];
int main(void) {
    for (int i = 0; i < 16; ++i) {
        if (i < 20)
            a[2*i + 1] = 7*i + 3;
    }
    return 0;
}
`

func loopListing(t *testing.T, path, code string) (mcs51.Output, *mcs51.SourceListing, report) {
	t.Helper()
	if err := os.WriteFile(path, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	dev, _ := target.Parse("efm8sb10f8g")
	src := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Target: dev, Listing: src})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("loop", out, src)
	if err != nil {
		t.Fatal(err)
	}
	return out, src, r
}

func TestOptimizedLoops(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.c")
	for pad := 0; pad < 2; pad++ {
		out, _, r := loopListing(t, path, strings.Repeat("\n", pad)+loopExample)
		dev, _ := target.Parse("efm8sb10f8g")
		plain, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Target: dev})
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(plain.Image, out.Image) || plain.Listing != out.Listing {
			t.Fatal("listing annotations changed firmware or plain assembly")
		}
		notes := map[int]string{}
		for _, n := range r.Remarks {
			notes[n.Line] += n.Text
		}
		for _, want := range []string{"Pointer to a + 1 byte", "+= 2 bytes", "Derived value starts at 3", "+= 7", "Countdown for i starts at 16"} {
			if !strings.Contains(notes[3+pad], want) {
				t.Fatalf("missing %q in %v", want, notes)
			}
		}
		if notes[4+pad] != "Condition proven true here" || len(r.Counters) != 1 || r.Counters[0].Values[6] != "6" {
			t.Fatal(notes, r.Counters)
		}
	}
	for _, tc := range []struct {
		loop  string
		count int
		last  string
	}{
		{"int i=17;i>0;i-=2", 9, "1"}, {"int i=0;i<256;i++", 256, "255"}, {"int i=0;i<x;i++", 0, ""},
	} {
		_, _, r := loopListing(t, path, "volatile unsigned char x; void main(void){for("+tc.loop+")x++;}")
		if tc.count == 0 {
			if len(r.Counters) > 0 {
				t.Fatal(r.Counters)
			}
			continue
		}
		if len(r.Counters) != 1 || len(r.Counters[0].Values) != tc.count || r.Counters[0].Values[tc.count-1] != tc.last {
			t.Fatal(r.Counters)
		}
	}
	_, _, r := loopListing(t, path, `volatile unsigned char x,n;
 [[djnz51::hot(3)]] void main(void){for(int i=0;i<4;i++){if(n)continue;x=i;}}`)
	var copies []string
	for _, row := range r.Rows {
		if strings.HasPrefix(row.Optimization, "Iteration ") {
			copies = append(copies, row.Substitution)
		}
	}
	if strings.Join(copies, ",") != "i = 0,i = 1,i = 2,i = 3" {
		t.Fatal(copies)
	}
}

func TestOfflineLoopDebugger(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	out, src, _ := loopListing(t, filepath.Join(dir, "main.c"), loopExample)
	var buf bytes.Buffer
	if err := render(&buf, "loop", out, src); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
(async()=>{
 try{
  await el('simulate').onclick();
  const c=model.Counters[0];
  if(!el('s3').querySelector('.code').dataset.optimization.includes('Countdown'))throw Error('source badge');
  el('s4').querySelector('.code').click();
  if(!el('status').textContent.includes('proven true'))throw Error('removed test');
  let trips=0;
  for(let step=0;step<300;step++){
   const pc=djnz51Debug('state').pc;
   const value=el('registers').querySelector('.derived')?.textContent;
   if(pc>=c.Start&&pc<=c.End){
    if(!value?.startsWith('i = '+trips+' (derived from R'))throw Error(pc+' '+value);
    if(pc===c.End)trips++;
   }else if(value)throw Error('out of scope');
   else if(trips===16){finishCheck('PASS');return}
   el('step').click();
  }
  throw Error('incomplete loop');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
})();
</script>`
	runOfflinePage(t, browser, dir, buf.Bytes(), check)
}

func TestDirectCountdownScope(t *testing.T) {
	image := ihex.Image{0: 0x75, 1: 0x20, 2: 2, 3: 0, 4: 0xd5, 5: 0x20, 6: 0xfc}
	rows := []instruction{
		{PC: 0, Bytes: "75 20 02", Target: -1},
		{PC: 3, Bytes: "00", Target: -1},
		{PC: 4, Bytes: "D5 20 FC", Target: 3},
	}
	init := ir.Optimization{Kind: "countdown", Header: 1, Symbol: "i", Count: 2, Values: []string{"6", "4"}}
	update := init
	update.Kind = "decrement"
	marks := map[int]*ir.Optimization{0: &init, 4: &update}
	check := func(entries map[int][]int, want bool) {
		t.Helper()
		r := report{Rows: rows}
		r.trackCounter(2, &update, marks, image, entries)
		if (len(r.Counters) > 0) != want || want && (r.Counters[0].Register || r.Counters[0].Slot != 32) {
			t.Fatal(r.Counters)
		}
	}
	check(nil, true)
	check(map[int][]int{3: {12}}, false)
	rows[1].Others = []location{{Line: 3}}
	check(nil, false)
	rows[1].Others = nil
	image[1] = 0x21
	check(nil, false)
}

func TestCompactStateListing(t *testing.T) {
	const source = `volatile unsigned char out;
 static int state;
 void step(void){
   switch(state){
   case 0: out=5; state=300; return;
   case 300: out=6; state=556; return;
   case 556: out=7; state=0; return;
   }
 }
 void main(void){for(unsigned char i=0;i<36;i++)step();}
 `
	path := filepath.Join(t.TempDir(), "states.c")
	out, _, r := loopListing(t, path, source)
	dev, _ := target.Parse("efm8sb10f8g")
	plain, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Target: dev})
	if err != nil || !maps.Equal(plain.Image, out.Image) {
		t.Fatal("listing changed firmware", err)
	}
	var notes string
	for _, n := range r.Remarks {
		if n.Kind == "Compact state" {
			notes += n.Text + "\n"
		}
	}
	if !strings.Contains(notes, "Store state 300 encoded as byte 1") || !strings.Contains(notes, "Test state 556 encoded as byte 2") {
		t.Fatal(notes)
	}
	for _, region := range buildMemory(out.Map, r.Rows).Regions {
		for _, b := range region.Blocks {
			if strings.Contains(b.Kind, "0 → 0, 300 → 1, 556 → 2") && b.Size == 1 {
				return
			}
		}
	}
	t.Fatal("missing state legend")
}

func TestThreadSlotRemarks(t *testing.T) {
	dev, _ := target.Parse("efm8sb10f8g")
	src := new(mcs51.SourceListing)
	opts := mcs51.Options{Target: dev, Threads: 2, Listing: src, Semihosting: 32}
	files := []string{"../../benchmarks/threads/digits.c"}
	out, err := mcs51.CompileFilesWithOptions(files, nil, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("digits", out, src)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, note := range r.Remarks {
		if note.Kind == "Folded to constant" && strings.Contains(r.Files[note.File][note.Line-1], "thrd_current()") {
			got[note.Text] = true
		}
	}
	if !got["thrd_current() = 0 in print_result"] || !got["thrd_current() = 1 in print_result.irq1"] {
		t.Fatal(got)
	}
	opts.Listing = nil
	plain, err := mcs51.CompileFilesWithOptions(files, nil, nil, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(plain.Image, out.Image) {
		t.Fatal("listing changed firmware")
	}
}

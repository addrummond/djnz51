package listing

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/addrummond/djnz51/internal/mcs51"
)

// Two lengths let the linker share a prefix while keeping different
// source positions for the last value in the accumulator.
const packetExample = `
typedef unsigned char byte;
#define PREFIX (0x82u)
#define TAG 0xB0
#define HIGH 0x10
volatile byte result[8], input;
void send(const byte *p, byte n) {
 if (!n || n > 4) return;
 for (byte i=0; i<n; ++i) {
  result[2*i]=PREFIX;
  result[2*i+1]=p[i];
 }
 result[7]=2*n;
}
void packet(byte x, byte y) {
 const byte data[] = {TAG+x,
                      0+(y&15),
                      HIGH+(y>>4)};
 send(data, sizeof(data));
}
void shortPacket(byte y) {
 const byte data[] = {y&15,
                      HIGH+(y>>4)};
 send(data, sizeof(data));
}
void main(void) {
 for (;;) {
  packet(input,input);
  shortPacket(input);
  packet(input,input);
  shortPacket(input);
 }
}
`

func TestPacketValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "packet.c")
	out, _, r := loopListing(t, path, packetExample)
	plain, err := mcs51.CompileFilesWithOptions([]string{path}, nil, nil, mcs51.Options{Target: out.Map.Device()})
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(plain.Image, out.Image) {
		t.Fatal("listing changed machine code")
	}
	var text []string
	for _, f := range r.Functions {
		if f.Name == "packet" {
			text = append(text, f.Summary...)
		}
	}
	for _, row := range r.Rows {
		if row.Owner == "shortPacket" && strings.Contains(row.Meaning, "data[2]") {
			t.Fatalf("borrowed the other caller’s array index at %04X", row.PC)
		}
		if row.Owner != "packet" {
			continue
		}
		text = append(text, row.Op+" "+row.Meaning+" "+row.Note)
		for _, part := range row.Expansion {
			text = append(text, part.Op+" "+part.Meaning)
		}
	}
	for _, want := range []string{"TAG", "PREFIX", "data[1] = y & 0x0F", "data[2] = (y >> 4) + HIGH", "n = 3", "3 iterations", "condition at L", "data · 3 bytes, no RAM allocated", "result[3] = data[1]", "result[5] = data[2]", "shared with shortPacket"} {
		if !strings.Contains(strings.Join(text, "\n"), want) {
			t.Fatalf("missing %s in %s", want, strings.Join(text, "\n"))
		}
	}
	other, _, again := loopListing(t, path, "\n"+strings.ReplaceAll(packetExample, "TAG", "HEADER"))
	if !maps.Equal(out.Image, other.Image) {
		t.Fatal("source-only change affected linked image")
	}
	for _, row := range again.Rows {
		if row.Owner == "packet" && strings.Contains(row.Meaning, "HEADER") {
			return
		}
	}
	t.Fatal("missing renamed macro")
}

func TestOfflinePacketValues(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	out, src, _ := loopListing(t, filepath.Join(dir, "main.c"), packetExample)
	var page bytes.Buffer
	if err := render(&page, "packet", out, src); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
try{
 const fn=byName.get('packet'),block=el('a'+index.get(fn.PC)).parentElement;
 block.querySelector('summary').click();
 if(!block.querySelector('details').open)throw Error('summary');
 const toggle=block.querySelector('button[aria-expanded]');
 toggle.click();
 const box=block.querySelector('.expansion');
 if(box.hidden||!box.textContent.includes('HIGH'))throw Error('expansion');
 const reg=[...block.querySelectorAll('.line .reg')].find(s=>s.title.includes('= data[1]')&&s.closest('.line').textContent.includes('result[3]'));
 reg.onmouseenter();
 if(!block.querySelector('.reg.def')||!reg.classList.contains('use'))throw Error('highlight');
 reg.onmouseleave();
 if(block.querySelector('.reg.def'))throw Error('highlight remains');
 toggle.click();
 if(!box.hidden)throw Error('collapse');
 const link=block.querySelector('details a[href^="#pc-"]');
 link.click();
 if(!el('a'+index.get(Number(link.textContent))).classList.contains('active'))throw Error('shared code link');
 finishCheck('PASS');
}catch(e){finishCheck('FAIL '+(e.stack||e))}
</script>`
	runOfflinePage(t, browser, dir, page.Bytes(), check)
}

func TestOutlineSummary(t *testing.T) {
	body := []instruction{{PC: 0xBA6}, {PC: 0xBAE, Op: "RET", Bytes: "22"}}
	sites := outlineSites{count: 2, bytes: 6}
	if got := sites.summary(body, "vprintf"); got != "Extracted shared code at 0x0BA6 · 2 call sites · 1 byte saved" {
		t.Fatal(got)
	}
	sites.bytes = 5 // One ACALL and one LCALL.
	if got := sites.summary(body, "vprintf"); !strings.HasSuffix(got, "2 bytes saved") {
		t.Fatal(got)
	}
	body[1].Op, body[1].Bytes = "SJMP", "80 00"
	if got := sites.summary(body, "vprintf"); !strings.HasSuffix(got, "10 bytes of shared code") {
		t.Fatal(got)
	}
}

func TestRegisterBoundaries(t *testing.T) {
	for _, stop := range []instruction{{Op: "LCALL", Target: 100}, {Op: "MOV 0x05, A"}, {Op: "MOV R5, #0x13", Handwritten: true}, {Op: "MUL AB"}} {
		s := flow{regs: map[string]value{}}
		before := s.define("R5", value{expr: "x", label: "x"})
		s.step(&stop)
		after := instruction{Op: "MOV A, R5"}
		s.step(&after)
		for _, use := range after.Registers {
			if use.Read == before.id || use.Meaning == "x" {
				t.Errorf("%s leaked x into %+v", stop.Op, use)
			}
		}
	}
}

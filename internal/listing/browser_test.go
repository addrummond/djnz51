package listing

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/addrummond/djnz51/internal/mcs51"
	"github.com/addrummond/djnz51/internal/peripheral"
	"github.com/addrummond/djnz51/internal/peripheral/testdata"
	"github.com/addrummond/djnz51/internal/target"
)

// Exercise the shipped module in a real offline file, including its CSP
// and JS bridge. Do not connect to an existing browser profile.
func TestOfflineDebugger(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "tick.c")
	const src = "volatile unsigned char tick;\n\nvoid main(void) {\n for (;;) {\n  tick++;\n }\n}\n"
	if err := os.WriteFile(input, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	s := new(mcs51.SourceListing)
	dev, _ := target.Parse("efm8sb10f2g")
	out, err := mcs51.CompileFilesWithOptions([]string{input}, nil, nil, mcs51.Options{Target: dev, Listing: s})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := render(&buf, "tick", out, s); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
(async()=>{
 const assert=(ok,why)=>{if(!ok)throw Error(why)};
 const click=id=>el(id).click();
 try{
  const range=document.createRange(),selection=getSelection();
  range.setStart(el('s1').querySelector('.code'),0);
  range.setEndAfter(el('s5').querySelector('.code'));
  selection.removeAllRanges();
  selection.addRange(range);
  assert(selection.toString()==='volatile unsigned char tick;\n\nvoid main(void) {\n for (;;) {\n  tick++;','source selection '+JSON.stringify(selection.toString()));
  selection.removeAllRanges();
  await el('simulate').onclick();
  assert(!el('debug').hidden,el('status').textContent);
  const loop=document.querySelector('#asm .branch.loop.bottom');
  assert(loop,'loop back edge');
  const branch=rows[Number(loop.parentElement.id.slice(1))];
  const tip=el('a'+index.get(branch.Target)).querySelector('.branch.loop.top.tip');
  assert(tip && tip.getBoundingClientRect().right < tip.parentElement.querySelector('.bytes').getBoundingClientRect().left,'loop target in address gutter');
  click('step');
  assert(djnz51Debug('state').cycles===4,'LJMP');
  assert(!el('space').textContent.includes('XDATA') && el('stats').textContent.includes('SYSCLKs'),'device');
  el('space').value='SFR';el('space').onchange();
  const inspectAt=addr=>{el('address').value=addr;el('address').oninput();return el('fields').textContent};
  assert(inspectAt('A9').includes('CLKSEL = 0x82')&&inspectAt('A9').includes('CLKRDY=1'),'register decode');
  assert(inspectAt('99').includes('SBUF0'),'default page');
  const drive=[...el('symbol').options].find(o=>o.text.startsWith('P0DRV '));
  el('symbol').selectedIndex=drive.index;el('symbol').onchange();
  assert(el('write').disabled&&el('fields').textContent.includes('Select page 0F'),'inactive alias');
  inspectAt('A7');el('value').value='0F';click('write');
  assert(inspectAt('99').includes('P0DRV'),'page F');
  inspectAt('A7');el('value').value='00';click('write');
  el('s3').firstChild.click();
  click('run');
  assert(el('state').textContent==='Breakpoint' && djnz51Debug('state').pc===byName.get('main').PC,'source breakpoint');
  const address=document.querySelector('.executing.stopped').firstChild;
  assert(parseFloat(getComputedStyle(address,'::after').borderLeftWidth)>0 && getComputedStyle(address,'::before').content.includes('●'),'PC pointer and breakpoint');
  const steps=djnz51Debug('state').steps,source=document.querySelector('#c .active').id;
  el('pc').value='0000';el('pc').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));
  assert(!document.querySelector('.active.executing'),'browsed away');
  el('registers').querySelector('button').click();
  assert(document.querySelector('.active.executing') && el(source).classList.contains('active'),'return to PC');
  assert(djnz51Debug('state').steps===steps,'navigation must not step');
  click('back');assert(el('pc').value==='0x0000','return to browsed address');
  click('clearBreak');
  document.querySelector('.executing').firstChild.click();
  const tick=[...el('symbol').options].find(o=>o.text==='tick');
  el('symbol').selectedIndex=tick.index;el('symbol').onchange();
  el('value').value='42';click('write');
  assert(el('dump').querySelector('b').textContent==='42','memory write');
  click('run');
  assert(el('dump').querySelector('b').textContent==='43','memory read');
  assert(el('state').textContent==='Breakpoint','assembly breakpoint');
  click('viewProfile');
  assert(el('hot').rows.length>1,'profile');
  el('hot').querySelector('button').click();
  click('reset');
  assert(djnz51Debug('state').pc===0 && djnz51Debug('profile').length===0,'reset');
  click('clearBreak');click('run');click('run');
  assert(el('state').textContent==='Paused' && djnz51Debug('state').steps>=25000,'pause');
  finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
})();
</script>`
	runOfflinePage(t, browser, dir, buf.Bytes(), check)
}

func TestOfflineSharedSlots(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "overlay.c")
	const src = `
 volatile unsigned char result;
 void main(void){
  volatile unsigned char a[1400], b[700], c[700];
  a[1399]=9; result=a[1399];
  b[699]=11; c[699]=22; result+=b[699]+c[699];
 }`
	if err := os.WriteFile(input, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	s := new(mcs51.SourceListing)
	dev, _ := target.Parse("efm8ub2")
	out, err := mcs51.CompileFilesWithOptions([]string{input}, nil, nil, mcs51.Options{Target: dev, Listing: s})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := render(&buf, "overlay", out, s); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
 try{
   showMemory();
   const slots=document.querySelector('table[aria-label="Shared slots"]');
   const ram=document.querySelector('table[aria-label="XDATA"]');
   if(slots.rows.length!==4||!slots.textContent.includes('0x02BC–0x0577'))throw Error('subranges');
   if(ram.rows.length!==3||!ram.textContent.includes('0x0000–0x0577'))throw Error('reservation');
   finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
</script>`
	runOfflinePage(t, browser, dir, buf.Bytes(), check)
}

func runOfflinePage(t *testing.T, browser, dir string, page []byte, check string) {
	t.Helper()
	// Keep the listing on file:// with its normal CSP. Once asynchronous
	// checks finish, navigate to a per-test loopback URL to report the result.
	// Chrome's stderr need not include JavaScript console messages.
	result := make(chan string, 1)
	route := "/" + rand.Text()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != route {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		select {
		case result <- r.URL.Query().Get("result"):
		default:
		}
	}))
	defer server.Close()
	report := `<script>
function finishCheck(message){
 location.replace('` + server.URL + route + `?result='+encodeURIComponent(String(message).slice(0,2000)));
}
window.addEventListener('error',e=>finishCheck('ERROR '+e.message));
window.addEventListener('unhandledrejection',e=>finishCheck('ERROR '+e.reason));
</script>`
	path := filepath.Join(dir, "offline.html")
	data := bytes.Replace(page, []byte("</html>"), []byte(report+check+"</html>"), 1)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path)}
	cmd := exec.CommandContext(ctx, browser, "--headless", "--disable-gpu", "--no-first-run", "--disable-background-networking", "--user-data-dir="+filepath.Join(dir, "profile"), u.String())
	var logs bytes.Buffer
	cmd.Stderr = &logs
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case msg := <-result:
		if cmd.Process.Signal(os.Interrupt) != nil {
			cancel()
		}
		<-done
		if msg != "PASS" {
			t.Fatalf("browser check failed: %s", msg)
		}
	case err := <-done:
		t.Fatalf("browser exited without a result (context %v, process %v):\n%s", ctx.Err(), err, logs.String())
	}
}

func TestHardwareDebugger(t *testing.T) {
	for _, name := range []string{"efm8sb1", "efm8bb3"} {
		t.Run(name, func(t *testing.T) { testHardwareDebugger(t, name) })
	}
}
func testHardwareDebugger(t *testing.T, name string) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	input := filepath.Join(dir, "blink.c")
	if err := os.WriteFile(input, []byte("volatile unsigned char tick;\nvoid main(void){for(int i=0;i<16;i++)tick++;}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := new(mcs51.SourceListing)
	dev, _ := target.Parse(name)
	out, err := mcs51.CompileFilesWithOptions([]string{input}, nil, nil, mcs51.Options{Target: dev, Listing: s})
	if err != nil {
		t.Fatal(err)
	}
	var offline, live bytes.Buffer
	if err = render(&offline, "blink", out, s); err != nil {
		t.Fatal(err)
	}
	if err = HardwarePage(&live, offline.Bytes()); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
(async()=>{
 try{
 const assert=(ok,why)=>{if(!ok)throw Error(why)};
 const calls=[];
 window.fetch=async(_,opts)=>{
  const cmd=JSON.parse(opts.body);calls.push(cmd);
  return {ok:true,json:async()=>({PCs:[cmd.Action==='step'?model.Counters[0].Start:(cmd.Breakpoints?.[0]??0)],State:cmd.Action,
   Registers:{A:42,B:1,PSW:0,SP:7,DPTR:0,R:[1,2,3,4,5,6,7,8]},IRAM:btoa('A'.repeat(256)),XRAM:btoa('B'.repeat(32))})};
 };
 await el('simulate').onclick();
 assert(el('state').textContent==='attach' && !el('debug').hidden,el('state').textContent);
 assert(!el('write')&&!el('reset')&&el('registers').textContent.includes('2A'),'hardware controls');
 el('s2').firstChild.click();
 await el('run').onclick();
 assert(calls.at(-1).Breakpoints.includes(byName.get('main').PC),'source breakpoint');
 const count=calls.length;
 el('pc').value='0000';el('pc').dispatchEvent(new KeyboardEvent('keydown',{key:'Enter'}));
 el('registers').querySelector('button').click();
 assert(document.querySelector('.active.executing') && el('s2').classList.contains('active') && calls.length===count,'local PC navigation');
 await el('step').onclick();
 assert(calls.at(-1).Action==='step','step');
 const c=model.Counters[0];
 assert(el('registers').textContent.includes('i = '+(16-c.Slot-1)+' (derived from R'+c.Slot+')'),'hardware loop value');
 el('space').value='XDATA';await el('space').onchange();
 await new Promise(resolve=>setTimeout(resolve,10));
 assert(el('dump').textContent.includes('42 42'),'XRAM');
 el('address').value=hex(model.Target.XDATABytes-1);
 await el('address').onchange();
 assert(calls.at(-1).XRAM===model.Target.XDATABytes-32,'last XRAM window');
 await el('simulate').onclick();
 assert(calls.at(-1).Action==='detach'&&el('step').disabled,'detach');
 finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
})();
</script>`
	runOfflinePage(t, browser, dir, live.Bytes(), check)
}

func TestOfflineConsole(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	for _, family := range []string{"efm8sb1", "efm8bb3", "efm8lb1"} {
		t.Run(family, func(t *testing.T) { checkOfflineConsole(t, browser, family) })
	}
}

func checkOfflineConsole(t *testing.T, browser, family string) {
	dir := t.TempDir()
	input := filepath.Join(dir, "console.c")
	const src = `#include <device.h>
#include <stdio.h>
void main(void) {
 TMOD=0x20; TH1=TL1=150; CKCON0=8; SCON0=0x50; TCON_TR1=1;
 while (!SCON0_RI) {}
 SBUF0=SBUF0;
 while (!SCON0_TI) {}
 printf("hi\n");
 for (;;) {}
}`
	if err := os.WriteFile(input, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	s := new(mcs51.SourceListing)
	dev, _ := target.Parse(family)
	out, err := mcs51.CompileFilesWithOptions([]string{input}, nil, nil, mcs51.Options{Target: dev, Listing: s, Semihosting: 32})
	if err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	r, err := build("console", out, s)
	if err != nil {
		t.Fatal(err)
	}
	if family == "efm8lb1" {
		// No default plugin. Exercise the override with compatible UART registers.
		bb3, _ := target.Parse("efm8bb3")
		r.Plugin = peripheral.Default(bb3)
	}
	if err := renderReport(&page, r, false); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
(async()=>{
 try{
  await el('simulate').onclick();
  el('consoleInput').value='X';el('sendLine').click();
  el('run').click();
  const output=el('consoleOutput'),source=el('consoleSource');
  if(el('consolePane').hidden||output.textContent!=='Xhi\n')throw Error('combined '+output.textContent+' '+el('state').textContent);
  let copied;
  Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{copied=text}}});
  for(const [value,want] of [['0','X'],['1','hi\n'],['all','Xhi\n']]){
   source.value=value;source.onchange();
   if(output.textContent!==want)throw Error('filter '+value);
   el('copyConsole').click();
   if(copied!==want)throw Error('copy '+value);
  }
  el('toggleConsole').click();
  if(el('memoryPane').hidden)throw Error('memory');
  el('reset').click();
  if(output.textContent||!el('copyConsole').disabled)throw Error('reset');
  finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
})();
</script>`
	runOfflinePage(t, browser, dir, page.Bytes(), check)
}

func TestOfflinePrimes(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	s := new(mcs51.SourceListing)
	dev, _ := target.Parse("efm8sb1")
	out, err := mcs51.CompileFilesWithOptions([]string{"../../benchmarks/primes.c"}, nil, nil, mcs51.Options{Target: dev, Listing: s, Semihosting: 32})
	if err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	if err := render(&page, "primes", out, s); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
(async()=>{
 try{
  await el('simulate').onclick();
  el('run').click();
  for(let i=0;i<10 && el('run').textContent==='Pause';i++)await new Promise(r=>requestAnimationFrame(r));
  if(el('state').textContent!=='Program finished'||el('consolePane').hidden)throw Error(el('state').textContent);
  const primes='2 3 5 7 11 13 17 19 23 29 31 37 41 43 47 53 59 61 67 71 73 79 83 89 97';
  const expected=primes.split(' ').join('\n')+'\n';
  if(el('consoleOutput').textContent!==expected)throw Error(el('consoleOutput').textContent);
  let copied;
  Object.defineProperty(navigator,'clipboard',{value:{writeText:async text=>{copied=text}}});
  el('copyConsole').click();
  if(copied!==expected)throw Error('incomplete console copy');
  el('toggleConsole').click();
  const s=el('symbol');
  s.selectedIndex=[...s.options].find(o=>o.text==='composite').index;
  s.onchange();
  if(!el('dump').querySelector('b'))throw Error('missing selection');
  const decimal=[...el('fn').options].find(o=>o.value.endsWith('.__decimal_printf')).value;
  for(const [fn,file,fragment] of [[decimal,'<djnz51/format.h>','int __decimal_printf('],['__c2_trap','<semihosting>','void __c2_trap(']]){
   el('fn').value=fn;el('fn').dispatchEvent(new Event('change'));
   if(el('file').selectedOptions[0].text!==file||!el('c').textContent.includes(fragment))throw Error('source for '+fn);
  }
  el('fn').value=decimal;el('fn').dispatchEvent(new Event('change'));
  if(!el('fn').selectedOptions[0].text.includes('Specialized')||
     !el('asm').querySelector('.specialized')||!el('asm').textContent.includes('fmt = "%d\\n"'))throw Error('missing specialization');
  const call=[...el('asm').querySelectorAll('.annotated')].find(op=>op.querySelector('.note .specialized')?.title.includes('fmt = "%d\\n"'));
  if(!call?.querySelector('a[title="Jump to target"]')||!call.querySelector('.note').textContent.trim().startsWith('; '))throw Error('missing annotated call');
  const symbol=[...el('asm').querySelectorAll('.note span[title]')].find(span=>/^0x[0-9A-F]{2} /.test(span.title)&&span.textContent===span.title.slice(5));
  if(!symbol||!symbol.closest('.code').querySelector('.instruction').textContent.includes(symbol.title.slice(0,4)))throw Error('missing compact symbol');
  const dim=[...el('c').querySelectorAll('.unmapped .code')];
  for(const fragment of ['while (*fmt)', 'unsigned char c = *fmt++']){
   if(!dim.some(line=>line.textContent.includes(fragment)&&line.title))throw Error('missing dimmed line '+fragment);
  }
  if(el('c').querySelector('.mapped.unmapped'))throw Error('dimmed live code');
  const hints=[...el('asm').querySelectorAll('.context')].map(node=>node.textContent);
  for(const hint of ['Store into digits[]','Read from digits[]'])if(!hints.includes(hint))throw Error('missing '+hint);
  const removed=[...el('c').querySelectorAll('.eliminated .code')];
  if(!removed.some(line=>line.textContent.includes('magnitude = va_arg(args, unsigned)')&&line.title.includes('unreachable'))||
     el('c').querySelector('.mapped.eliminated'))throw Error('incorrect branch dimming');
  showMemory();
  const map=document.querySelector('main');
  const home=document.querySelector('header h1 a');
  if(home.textContent!==model.Name||home.href!==location.href.split('#')[0]||
     document.querySelector('header>a').hash!=='#listing')throw Error('memory navigation');
  for(const section of ['table[aria-label="CODE"]','table[aria-label="Frames"]','.stack code']){
   const badges=[...map.querySelectorAll(section+' .specialized')];
   if(badges.length!==1||!badges.some(b=>b.title.includes('fmt = "%d\\n"')&&b.previousSibling.textContent.includes(decimal)))throw Error('specialization in '+section);
  }
  if(!map.querySelector('details').textContent.includes('composite starts at XDATA 0x0000')||
     !map.textContent.includes('0xFE00')||!map.textContent.includes('Semihosted output'))throw Error('memory explanation');
  finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
})();
</script>`
	runOfflinePage(t, browser, t.TempDir(), page.Bytes(), check)
}

func TestOfflineMailbox(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "main.c")
	if err := os.WriteFile(src, []byte("void main(void){ for (;;) {} }"), 0600); err != nil {
		t.Fatal(err)
	}
	listing := new(mcs51.SourceListing)
	dev, _ := target.Parse("classic")
	out, err := mcs51.CompileFilesWithOptions([]string{src}, nil, nil, mcs51.Options{Target: dev, Listing: listing})
	if err != nil {
		t.Fatal(err)
	}
	r, err := build("mailbox", out, listing)
	if err != nil {
		t.Fatal(err)
	}
	r.Plugin, err = os.ReadFile("../peripheral/testdata/mailbox.wasm")
	if err != nil {
		t.Fatal(err)
	}
	r.Rows = nil
	for _, ins := range testdata.Program {
		r.Rows = append(r.Rows, instruction{PC: ins.PC, Bytes: fmt.Sprintf("% X", ins.Bytes), File: -1, Target: -1, Op: "instruction"})
	}
	var page bytes.Buffer
	if err := renderReport(&page, r, false); err != nil {
		t.Fatal(err)
	}
	runOfflinePage(t, browser, dir, page.Bytes(), `<script>
 (async()=>{try{
 await el('simulate').onclick();
 const debug=globalThis.djnz51Debug,buf=new Uint8Array(1);
 function read(){debug('memory','SFR',0x19,buf);return buf[0]}
 function write(a,v){debug('write','SFR',a,v)}
 if(read()!==65||read()!==65)throw Error('peek');
 write(0x1e,0x42);
 if(read()!==66)throw Error('bank reset');
 write(0x19,88);
 if(read()!==88)throw Error('poke');
 el('reset').click();
 if(read()!==65)throw Error('reset');
 el('consoleInput').value='X';el('sendLine').click();el('run').click();
 const output=el('consoleOutput'),source=el('consoleSource');
 if(output.textContent!=='AX)*H!L!'||debug('state').irqs!==2)throw Error('output '+output.textContent);
 source.value='2';source.onchange();
 if(source.selectedOptions[0].text!=='mail'||output.textContent!==')*!!')throw Error('channel');
 finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}})();
 </script>`)
}

func TestOfflineInterruptPriority(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "irq.c")
	const code = `#include <device.h>
[[djnz51::interrupt(1)]] void tick(void){}
volatile unsigned char level=2;
void main(void){IP=level;IE=0x82;for(;;) TCON=0x20;}`
	if err := os.WriteFile(src, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	dev, _ := target.Parse("efm8sb1")
	listing := new(mcs51.SourceListing)
	out, err := mcs51.CompileFilesWithOptions([]string{src}, nil, nil, mcs51.Options{Target: dev, Listing: listing})
	if err != nil || len(out.Warnings) != 0 {
		t.Fatal(err, out.Warnings)
	}
	var buf bytes.Buffer
	if err := render(&buf, "irq", out, listing); err != nil {
		t.Fatal(err)
	}
	runOfflinePage(t, browser, dir, buf.Bytes(), `<script>
(async()=>{
 try{
  await el('simulate').onclick();
  djnz51Debug('run',500,false);
  const msg=el('irqWarnings').textContent;
  if(!msg.includes('irq.c:2')||!msg.includes('vector 1 (tick) entered at PC 0x000B with priority 1, declared 0'))throw Error('warning '+msg);
  djnz51Debug('reset');
  if(el('irqWarnings').textContent)throw Error('stale warning');
  finishCheck('PASS');
 }catch(e){finishCheck('FAIL '+(e.stack||e))}
})();
</script>`)
}

func TestOfflineFoldedHeader(t *testing.T) {
	browser := os.Getenv("DJNZ51_CHROME")
	if browser == "" {
		t.Skip("set DJNZ51_CHROME to a headless Chromium executable")
	}
	src := new(mcs51.SourceListing)
	dev, _ := target.Parse("efm8sb10f8g")
	out, err := mcs51.CompileFilesWithOptions([]string{"../../benchmarks/threads/digits.c"}, nil, nil, mcs51.Options{Target: dev, Listing: src, Threads: 2, Semihosting: 32})
	if err != nil {
		t.Fatal(err)
	}
	var page bytes.Buffer
	if err := render(&page, "digits", out, src); err != nil {
		t.Fatal(err)
	}
	const check = `<script>
{
 const matchesHeader=line=>line.includes('else if (m->owner');
 const f=files.findIndex(lines=>lines?.some(matchesHeader));
 el('file').value=f;
 el('file').dispatchEvent(new Event('change'));
 const n=files[f].findIndex(matchesHeader)+1;
 const header=el('s'+n),body=el('s'+(n+1));
 const code=row=>row.querySelector('.code');
 if(getComputedStyle(code(header)).opacity>=1||getComputedStyle(code(body)).opacity>=1)throw Error('expected dimmed header and body');
 if(code(header).dataset.optimization!=='Test removed'||code(body).dataset.optimization!=='Branch removed')throw Error('missing optimization labels');
 if(byLine.has(key(f,n))&&!header.classList.contains('mapped'))throw Error('lost assembly link');
 finishCheck('PASS');
}
</script>`
	runOfflinePage(t, browser, t.TempDir(), page.Bytes(), check)
}

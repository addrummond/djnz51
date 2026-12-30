// Runs inside listing(), with access to its source and address indexes.
// The large module stays compressed until the first simulator session.
const panel=el('debug'),simulate=el('simulate'),breaks=new Set();
const space=el('space'),address=el('address'),symbol=el('symbol');
const byteHex=n=>hex(n).slice(-2);
let cpu,running=false,nextFrame,executing,atBreakpoint=false;

async function startCPU(){
 const halts=new Set(model.Halts);
 const decode=s=>Uint8Array.from(atob(s),c=>c.charCodeAt(0));
 const stream=new Blob([decode(wasmData)]).stream().pipeThrough(new DecompressionStream('gzip'));
 let output=[],profile;
 const host={
  output(source,b){output.push(source,b)},
  counter(pc,hits,cycles){profile.set(pc,[pc,Number(hits),Number(cycles),[]])},
  edge(pc,dst,n){profile.get(pc)[3].push([dst,Number(n)])}
 };
 // WebAssembly binds the guest exports directly. Only console and
 // debugger operations need JavaScript during execution.
 let peripheral;
 if(model.Plugin){
  const {instance}=await WebAssembly.instantiate(decode(model.Plugin),{host});
  peripheral=instance.exports;
  peripheral._initialize?.();
 }else{
  const unused=()=>{throw Error('No peripheral plugin')};
  peripheral={reset:unused,xpage:unused,owns:unused,read:unused,write:unused,peek:unused,poke:unused,advance:unused,pending:unused,ack:unused,reti:unused};
 }
 const module=await WebAssembly.compile(await new Response(stream).arrayBuffer());
 let core;
 const bytes=(bank,n)=>{
  const ptr=core.buffer(bank);
  return new Uint8Array(core.memory.buffer,ptr,n);
 };
 const check=ptr=>{
  if(ptr<=1)return ptr?'Breakpoint':'';
  const msg=new Uint8Array(core.memory.buffer,ptr,256);
  return new TextDecoder().decode(msg.subarray(0,msg.indexOf(0)));
 };
 // Each reset releases the previous session's profile and CPU heap.
 function resetCPU(){
  core=new WebAssembly.Instance(module,{host,peripheral}).exports;
  core._initialize();
  output=[];profile=null;
  const code=bytes(1,65536).fill(255),loaded=bytes(2,65536);
  for(const r of rows){
   const data=r.Bytes.split(' ').map(b=>parseInt(b,16));
   code.set(data,r.PC);loaded.fill(1,r.PC,r.PC+data.length);
  }
  const name=new TextEncoder().encode(model.Target.Name),h=model.Semihosting;
  bytes(0,64).set(name);
  const error=check(core.load(name.length,Number(!!model.Plugin),h?.Breakpoint||0,h?.Length||0,h?.Capacity||0));
  if(error)throw Error(error);
  el('irqWarnings').textContent='';
  const priorities=bytes(7,512);
  for(const irq of model.Memory.Interrupts||[])priorities[2*irq.Vector]=irq.Priority+1;
  const flags=bytes(3,65536);
  for(const pc of halts)flags[pc]=1;
  for(const pc of breaks)flags[pc]=1;
 }
 resetCPU();
 if(consoleButton){
  const source=el('consoleSource'),input=el('inputChannel');
  source.replaceChildren();input?.replaceChildren();
  const names=new Set(['all','semihosting']);
  for(let id=0;input&&id<256;id++){
   if(id===1)continue;
   let name='';
   for(let i=0;i<32;i++){
    const v=peripheral.channel(id,i);
    if(!v)break;
    if(v<0||v>127)throw Error('Invalid console channel');
    name+=String.fromCharCode(v);
   }
   if(!name)break;
   if(names.has(name)||!/^[a-z0-9_-]+$/.test(name))throw Error('Invalid console channel');
   names.add(name);
   source.add(new Option(name,id));
   if(peripheral.channel(id,32))input.add(new Option(name,id));
  }
  if(model.Semihosting)source.add(new Option('Semihosting',1));
  if(source.length>1)source.add(new Option('All sources','all'),0);
  source.selectedIndex=0;
  consoleButton.hidden=!source.length;
  if(input){
   input.hidden=input.length<2;
   el('consoleInput').hidden=el('sendLine').hidden=!input.length;
   if(input.length===1)el('consoleInput').placeholder=input.options[0].text+' input';
  }
 }
 const banks={CODE:[1,65536],IRAM:[4,256],XDATA:[5,65536],SFR:[6,128]};
 const state=i=>Number(core.state(i));
 cpu=globalThis.djnz51Debug=(action,a,b,c)=>{
  switch(action){
  case 'console':{
   if(!output.length)return null;
   const data=Uint8Array.from(output);output=[];return data;
  }
  case 'input':for(const v of new TextEncoder().encode(a))peripheral.input(Number(el('inputChannel').value),v);break;
  case 'reset':resetCPU();break;
  case 'break':bytes(3,65536)[a]=Number(b||halts.has(a));break;
  case 'run':{
   const result=check(core.run(BigInt(Math.min(Math.max(a,0),50000)),Number(b)));
   if(model.Memory.Interrupts?.length){
    const priorities=bytes(7,512);
    const warnings=model.Memory.Interrupts.filter(i=>priorities[2*i.Vector]&128).map(i=>
     `Warning at ${i.Location||i.Handler} — vector ${i.Vector} (${i.Handler}) entered at PC 0x${hex(i.Address)} with priority ${priorities[2*i.Vector+1]}, declared ${i.Priority}.`);
    el('irqWarnings').textContent=warnings.join(' ');
   }
   return result==='Breakpoint'&&halts.has(state(0))?'Program finished':result;
  }
  case 'state':return {pc:state(0),steps:state(1),cycles:state(2),peak:state(3),irqs:state(4),irqCycles:state(5)};
  case 'memory':{
   const src=bytes(...banks[a]).subarray(b,b+c.length);
   c.set(src);return src.length;
  }
  case 'write':
   if(a==='SFR')core.edit(b|128,c);
   if(a==='IRAM'||a==='XDATA')bytes(...banks[a])[b]=c;
   break;
  case 'profile':profile=new Map();core.profile();return [...profile.values()];
  }
 };
}

// Keep the most recent 32 KiB as source/byte pairs. Filtering the raw
// history also handles UTF-8 characters split across simulator batches.
const consoleButton=el('toggleConsole'),logView=el('consoleOutput');
let historyBytes=new Uint8Array(),firstOutput=true;
function showConsole(open){
 el('memoryPane').hidden=open;
 el('consolePane').hidden=!open;
 consoleButton.setAttribute('aria-expanded',String(open));
 if(open)drawConsole();
}
function drawConsole(){
 const source=el('consoleSource').value,bytes=new Uint8Array(historyBytes.length/2);
 let n=0;
 for(let i=0;i<historyBytes.length;i+=2){
  if(source==='all'||historyBytes[i]===Number(source))bytes[n++]=historyBytes[i+1];
 }
 logView.textContent=new TextDecoder().decode(bytes.subarray(0,n));
 logView.scrollTop=logView.scrollHeight;
 el('copyConsole').disabled=!n;
}
function drainConsole(){
 if(!consoleButton)return;
 const data=cpu('console');
 if(!data)return;
 const tail=data.subarray(Math.max(0,data.length-65536));
 if(historyBytes.length+data.length>65536)el('consoleLimit').hidden=false;
 const keep=Math.min(historyBytes.length,65536-tail.length);
 const next=new Uint8Array(keep+tail.length);
 next.set(historyBytes.subarray(historyBytes.length-keep));
 next.set(tail,keep);historyBytes=next;
 if(firstOutput){firstOutput=false;showConsole(true)}
 else if(!el('consolePane').hidden)drawConsole();
}
if(consoleButton){
 consoleButton.onclick=()=>{firstOutput=false;showConsole(el('consolePane').hidden)};
 el('consoleSource').onchange=drawConsole;
 const feedback=el('copyStatus');
 let feedbackTimer;
 el('copyConsole').onclick=async()=>{
  // Snapshot the selected stream before the next simulator batch appends data.
  const text=logView.textContent;
  let copied=false;
  try{
   await navigator.clipboard.writeText(text);
   copied=true;
  }catch{
   // Some browsers restrict the async clipboard API on local files.
   const field=document.createElement('textarea');
   field.value=text;field.style.position='fixed';field.style.top='-100vh';
   document.body.append(field);field.select();
   try{copied=document.execCommand('copy')}catch{}
   field.remove();el('copyConsole').focus({preventScroll:true});
  }
  clearTimeout(feedbackTimer);
  feedback.textContent=copied?'Copied':'Copy blocked. Select the output and copy manually.';
  feedbackTimer=setTimeout(()=>{feedback.textContent=''},copied?2000:6000);
 };
 el('clearConsole').onclick=()=>{
  historyBytes=new Uint8Array();el('consoleLimit').hidden=true;feedback.textContent='';drawConsole();
 };
 const input=el('consoleInput');
 if(input){
  el('sendLine').onclick=()=>{cpu('input',input.value+'\n');input.value='';input.focus()};
  input.onkeydown=e=>{if(e.key==='Enter')el('sendLine').click()};
 }
}

function executable(i){return rows[i]&&!rows[i].Op.startsWith('DB ')}
function linePC(n){
 const k=key(currentFile,n);
 return (entries.get(k)||byLine.get(k)||[]).filter(executable).map(i=>rows[i].PC);
}
function sourceBreakpoint(row,n){
 row.classList.toggle('stopped',linePC(n).some(pc=>breaks.has(pc)));
 row.firstChild.onclick=e=>{
  if(panel.hidden)return;
  e.stopPropagation();toggle(linePC(n));
 };
}
function toggle(pcs,clear=false){
 if(hardware&&running)return;
 const enable=!clear&&!pcs.every(pc=>breaks.has(pc));
 if(hardware&&enable&&new Set([...breaks,...pcs]).size>4){
  el('state').textContent='Four hardware slots available. Select individual instructions.';return;
 }
 for(const pc of pcs){
  if(enable)breaks.add(pc);else breaks.delete(pc);
  if(!hardware)cpu('break',pc,enable);
  el('a'+index.get(pc)).classList.toggle('stopped',enable);
 }
 for(const row of el('c').querySelectorAll('.mapped')){
  const n=Number(row.id.slice(1));
  row.classList.toggle('stopped',linePC(n).some(pc=>breaks.has(pc)));
 }
 el('clearBreak').textContent='Clear all ('+breaks.size+')';
 el('clearBreak').disabled=!breaks.size;
}
function setupBreakpoints(){
 for(const [i,r] of rows.entries()){
  if(!executable(i))continue;
  el('a'+i).firstChild.onclick=e=>{
   if(panel.hidden)return;
   e.stopPropagation();toggle([r.PC]);
  };
 }
 toggle([]);
 el('toggleBreak').onclick=()=>{
  if(executable(current))toggle([rows[current].PC]);
  else el('state').textContent='Select an instruction';
 };
 el('clearBreak').onclick=()=>toggle([...breaks],true);
}

const ranges={IRAM:[0,255],SFR:[128,255],XDATA:[0,model.Target.XDATABytes-1],CODE:[0,model.Target.FlashBytes-1]};
function read(bank,at,size){
 const dst=new Uint8Array(size);
 cpu('memory',bank,at-ranges[bank][0],dst);
 return dst;
}
function parseHex(input,max){
 const text=input.value.trim();
 if(!/^(0x)?[a-f0-9]+$/i.test(text))return NaN;
 const n=parseInt(text,16);
 return n<=max?n:NaN;
}
function inspect(){
 if(!cpu)return;
 const bank=space.value,[min,max]=ranges[bank],at=parseHex(address,max);
 const valid=at>=min;
 let inactive=false;
 const details=el('fields');details.hidden=true;
 if(valid&&bank==='SFR'&&model.Registers){
  const selector=model.Registers.find(r=>r.Name==='SFRPAGE');
  const page=selector?byteHex(read('SFR',selector.Address,1)[0]):'00';
  const reg=model.Registers.find(r=>r.Address===at&&(r.Page==='all'||r.Page===page));
  details.hidden=false;
  details.textContent='Page '+page+' · ';
  const requested=symbol.selectedOptions[0]?.dataset.page;
  inactive=!!requested&&requested!==page;
  if(inactive)details.append('Select page '+requested+' via SFRPAGE to access this symbol. ');
  if(!reg)details.append('No mapped register');
  else{
   const value=read('SFR',at,1)[0];
   tag(details,'',reg.Name+' = 0x'+byteHex(value),'b');
   details.append(' · reset 0x'+byteHex(reg.Reset)+(reg.Known===255?'':' (known mask 0x'+byteHex(reg.Known)+')'));
   const parts=(reg.Fields||[]).map(f=>{
    const n=(value&f.Mask)/(f.Mask&-f.Mask);
    const meaning=f.Values?.find(v=>v.Code===n);
    return f.Name+'='+n+(meaning?' ('+meaning.Name+')':'')+(f.Access==='RW'?'':' ['+f.Access+']');
   });
   details.append(document.createElement('br'),parts.join(' · '));
  }
 }
 el('write').disabled=running||bank==='CODE'||!valid||inactive;
 el('value').disabled=bank==='CODE'||inactive;
 const dump=el('dump');dump.replaceChildren();
 if(!valid){dump.textContent='Enter an address from '+hex(min)+' to '+hex(max);return}
 const start=Math.min(at&0xfff0,(max-16)&0xfff0);
 const bytes=read(bank,start,Math.min(32,max-start+1));
 drawBytes(bank,start,at,bytes);
}
function drawBytes(bank,start,at,bytes){
 const dump=el('dump');dump.replaceChildren();
 for(const [j,v] of bytes.entries()){
  if(j%16===0)dump.append((j?'\n':'')+hex(start+j)+'  ');
  if(start+j===at)tag(dump,'',byteHex(v),'b');
  else dump.append(bank==='CODE'&&!indexByte.has(start+j)?'··':byteHex(v));
  dump.append(' ');
 }
}
const indexByte=new Set();
function setupMemory(){
 for(const r of rows)for(let j=0;j<r.Bytes.length;j+=3)indexByte.add(r.PC+j/3);
 if(!hardware&&model.Registers){
  const group=tag(symbol,'',undefined,'optgroup');group.label='Device registers';
  for(const r of [...model.Registers].sort((a,b)=>a.Name.localeCompare(b.Name))){
   const page=r.Page==='all'?'':' · page '+r.Page;
   const option=new Option(r.Name+page,'SFR:'+hex(r.Address));
   if(page)option.dataset.page=r.Page;
   group.append(option);
  }
 }
 for(const r of model.Memory.Regions){
  if(r.Name==='Frames')continue;
  const group=tag(symbol,'',undefined,'optgroup');group.label=r.Name;
  for(const b of r.Blocks){
   if(!b.Kind||hardware&&['SFR','SBIT','CODE'].includes(r.Name))continue;
   if(r.Name==='SFR'&&model.Registers?.some(reg=>reg.Name===b.Name))continue;
   let bank=r.Name,at=b.Start;
   if(bank==='BIT')at=32+(at>>3);
   if(bank==='SBIT'){bank='SFR';at&=248}
   if(!(bank in ranges))bank='IRAM';
   const label=b.Name+(r.Name.endsWith('BIT')?' · bit '+(b.Start%8):'');
   group.append(new Option(label,bank+':'+hex(at)));
  }
 }
 if(hardware)return;
 symbol.onchange=()=>{
  if(!symbol.value)return;
  [space.value,address.value]=symbol.value.split(':');inspect();
 };
 space.onchange=()=>{symbol.selectedIndex=0;address.value=hex(ranges[space.value][0]);inspect()};
 address.oninput=()=>{symbol.selectedIndex=0;inspect()};
 el('write').onclick=()=>{
  const [min,max]=ranges[space.value],at=parseHex(address,max),v=parseHex(el('value'),255);
  if(!(at>=min)||isNaN(v)){el('state').textContent='Enter a hex byte (00–FF)';return}
  cpu('write',space.value,at,v);
  refresh('Wrote '+byteHex(v)+' at '+hex(at),false);
 };
 el('value').onkeydown=e=>{if(e.key==='Enter')el('write').click()};
}

function refresh(reason,follow=true){
 drainConsole();
 const s=cpu('state'),sfr=read('SFR',128,128),psw=sfr[0x50],regs=read('IRAM',psw&24,8);
 el('state').textContent=reason;
 el('stats').textContent=s.steps.toLocaleString()+' instructions · '+s.cycles.toLocaleString()+' '+model.Target.Unit+' · peak SP '+byteHex(s.peak);
 drawRegisters(s.pc,sfr[0x60],sfr[0x70],sfr[3]*256+sfr[2],sfr[1],psw,regs,slot=>read('IRAM',slot,1)[0]);
 inspect();
 if(follow)followPC(s.pc);
}
function drawRegisters(pc,a,b,dptr,sp,psw,regs,direct){
 const box=el('registers');box.replaceChildren();
 function reg(name,value){
  const field=tag(box,'',name+' ');
  tag(field,'',value,'b');
 }
 if(index.has(pc)){
  const field=tag(box,'','PC ');
  const button=jumpButton(field,hex(pc),'Show current instruction',()=>jump(pc));
  button.setAttribute('aria-label','Show current instruction at 0x'+hex(pc));
 }else reg('PC',hex(pc));
 reg('A',byteHex(a));reg('B',byteHex(b));
 reg('DPTR',hex(dptr));reg('SP',byteHex(sp));reg('PSW',byteHex(psw));
 reg('CY',psw>>7);reg('AC',psw>>6&1);reg('OV',psw>>2&1);reg('P',psw&1);reg('Bank',psw>>3&3);
 regs.forEach((v,i)=>reg('R'+i,byteHex(v)));
 const sub=rows[index.get(pc)]?.Substitution;
 if(sub)tag(box,'derived',sub+' (unrolled)');
 for(const c of model.Counters||[]){
  if(pc<c.Start||pc>c.End||!index.has(pc))continue;
  const raw=c.Register?regs[c.Slot]:direct(c.Slot);
  const remaining=raw===0?256:raw;
  const iteration=c.Values.length-remaining;
  if(c.Values[iteration]===undefined)continue;
  const slot=c.Register?'R'+c.Slot:'IRAM 0x'+byteHex(c.Slot);
  const field=tag(box,'derived',c.Name+' = '+c.Values[iteration]+' (derived from '+slot+')');
  field.title='Loop body iteration '+(iteration+1)+' of '+c.Values.length+' · '+remaining+' remaining including this one';
 }
}
function followPC(pc){
 executing?.classList.remove('executing');
 const i=index.get(pc);
 executing=el('a'+i);
 executing?.classList.add('executing');
 if(i!==undefined)pick(i);
}
function stop(reason){
 running=false;atBreakpoint=reason==='Breakpoint';cancelAnimationFrame(nextFrame);
 el('run').textContent='Run';
 el('step').disabled=el('viewProfile').disabled=false;
 refresh(reason);
}
function batch(){
 const reason=cpu('run',25000,false);
 if(reason){stop(reason);return}
 refresh('Running',false);
 nextFrame=requestAnimationFrame(batch);
}
el('run').onclick=()=>{
 if(running){stop('Paused');return}
 running=true;
 el('run').textContent='Pause';
 el('step').disabled=el('viewProfile').disabled=true;
 // Resume past a breakpoint once, even on a self-loop.
 const reason=cpu('run',1,atBreakpoint);
 if(reason)stop(reason);else batch();
};
el('step').onclick=()=>stop(cpu('run',1,true)||'Stepped');
el('reset').onclick=()=>{cpu('reset');if(consoleButton){el('clearConsole').click();firstOutput=true}stop('Reset')};
el('viewProfile').onclick=()=>{
 const body=el('hot');body.replaceChildren();
 const s=cpu('state');
 el('totals').textContent=s.steps+' instructions · '+s.cycles+' '+model.Target.Unit+' including '+s.irqCycles+' entry cycles for '+s.irqs+' interrupts · peak SP '+byteHex(s.peak);
 for(const [pc,hits,cycles,next] of cpu('profile').sort((a,b)=>b[2]-a[2]||a[0]-b[0])){
  const tr=body.insertRow(),i=index.get(pc),r=rows[i],cell=tr.insertCell();
  if(r)jumpButton(cell,hex(pc),'Show instruction',()=>{el('profile').close();pick(i,true)});
  else cell.textContent=hex(pc);
  tr.insertCell().textContent=hits;
  tr.insertCell().textContent=cycles;
  tr.insertCell().textContent=r?(r.Owner?r.Owner+' · ':'')+r.Op+(r.Target>=0?' 0x'+hex(r.Target):''):'';
  tr.insertCell().textContent=next.sort((a,b)=>a[0]-b[0]).map(([dst,n])=>hex(dst)+' ('+n+')').join(', ');
 }
 el('profile').showModal();
};
simulate.onclick=async()=>{
 if(!cpu){
  simulate.disabled=true;simulate.textContent='Loading…';
  try{
   await startCPU();setupBreakpoints();setupMemory();
  }catch(err){
   status('Simulator unavailable · '+err.message);return;
  }finally{simulate.disabled=false;simulate.textContent='Simulator'}
 }
 if(running)stop('Paused');
 panel.hidden=!panel.hidden;
 simulate.setAttribute('aria-expanded',String(!panel.hidden));
 document.body.classList.toggle('debugging',!panel.hidden);
 if(!panel.hidden)refresh('Paused');
};

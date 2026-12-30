// The hardware page is served only by a local C2 session.
{
 const client=crypto.randomUUID();
 let attached=false, heartbeat, snapshot;
 const state=el('state');
 const runButton=el('run'), stepButton=el('step');
 for(const id of ['reset','viewProfile','write','value'])el(id).remove();
 for(const option of [...space.options])if(!['IRAM','XDATA'].includes(option.value)||ranges[option.value][1]<0)option.remove();
 runButton.textContent='Continue';
 const decode=s=>Uint8Array.from(atob(s),c=>c.charCodeAt(0));
 function windowStart(){
  const max=ranges[space.value][1];
  return Math.min(parseHex(address,max)&~15,max-31);
 }
 async function send(action){
  const body={Action:action,Client:client};
  if(action==='continue')body.Breakpoints=[...breaks];
  if(space.value==='XDATA')body.XRAM=windowStart();
  const response=await fetch(location.pathname,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body),keepalive:action==='detach'});
  if(!response.ok)throw Error((await response.text()).trim());
  return response.json();
 }
 function closePanel(message){
  el('registers').replaceChildren();
  attached=false;clearInterval(heartbeat);
  state.textContent=message;
  simulate.textContent='Disconnected';
  simulate.disabled=true;
  panel.querySelectorAll('button,input,select').forEach(node=>node.disabled=true);
 }
 function showBytes(){
  const max=ranges[space.value][1],at=parseHex(address,max),start=windowStart();
  if(isNaN(at)){el('dump').textContent='Enter an address from 00 to '+hex(max);return}
  const bytes=space.value==='XDATA'?decode(snapshot.XRAM):decode(snapshot.IRAM).slice(start,start+32);
  drawBytes(space.value,start,at,bytes);
 }
 async function command(action){
  if(running)return;
  el('registers').replaceChildren();
  running=true;
  for(const node of [simulate,runButton,stepButton,address,space,symbol])node.disabled=true;
  state.textContent=action==='continue'?'Running…':'Connecting…';
  try{
   const result=await send(action);
   if(action==='detach'){closePanel('Detached · CPU resumed');return}
   if(action==='attach'){
    attached=true;
    simulate.textContent='Detach';
    simulate.setAttribute('aria-expanded','true');
    panel.hidden=false;document.body.classList.add('debugging');
    heartbeat=setInterval(()=>{if(!running)send('ping').catch(e=>closePanel(e.message))},5000);
   }
   snapshot=result;
   const pc=result.PCs.at(-1),r=result.Registers;
   drawRegisters(pc,r.A,r.B,r.DPTR,r.SP,r.PSW,r.R,slot=>decode(snapshot.IRAM)[slot]);
   state.textContent=result.State;
   el('stats').textContent=index.has(pc)?'C2 · CPU halted':'PC outside listing';
   showBytes();
   if(action!=='inspect')followPC(pc);
  }catch(e){
   panel.hidden=false;document.body.classList.add('debugging');
   closePanel(e.message);
  }finally{
   running=false;
   if(attached)for(const node of [simulate,runButton,stepButton,address,space,symbol])node.disabled=false;
  }
 }
 setupBreakpoints();setupMemory();
 simulate.onclick=()=>command(attached?'detach':'attach');
 runButton.onclick=()=>command('continue');
 stepButton.onclick=()=>command('step');
 const update=()=>space.value==='XDATA'?command('inspect'):showBytes();
 symbol.onchange=()=>{if(symbol.value){[space.value,address.value]=symbol.value.split(':');update()}};
 space.onchange=()=>{symbol.selectedIndex=0;address.value='0000';update()};
 address.onchange=()=>{symbol.selectedIndex=0;return update()};
 address.onkeydown=e=>{if(e.key==='Enter')address.blur()};
 window.addEventListener('pagehide',()=>{if(attached)send('detach').catch(()=>{})});
}

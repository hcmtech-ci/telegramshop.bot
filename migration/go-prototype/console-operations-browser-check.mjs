// Isolated UI contract preview. No production services or credentials are used.
import {createServer} from 'node:http';
import {readFile,writeFile,mkdir,mkdtemp,rm} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const browser=process.env.CONSOLE_BROWSER,output=process.env.CONSOLE_PREVIEWS;
if(!browser||!output)throw Error('Set CONSOLE_BROWSER and CONSOLE_PREVIEWS');
await mkdir(output,{recursive:true});
const root=new URL('./console-ui/',import.meta.url);
const calls=[];let revoked=false,seen=false;
const server=createServer(async(req,res)=>{
 const url=new URL(req.url,'http://localhost'),path=url.pathname;
 if(path.startsWith('/api/')){
  res.setHeader('Content-Type','application/json');
  const reply=x=>res.end(JSON.stringify(x));
  if(path==='/api/console/session')return reply({role:'owner',csrf:'synthetic',permissions:Object.fromEntries(['panels','keys','customers','monitoring','owner','plans','renewals','wallet','payments','security'].map(p=>[p,!revoked]))});
  if(revoked){res.writeHead(403);return reply({})}
  if(path==='/api/health/global')return reply({GlobalStop:false});
  if(path==='/api/console/notifications')return reply({items:[{ID:42,State:'completed',At:'2026-12-18T00:00:00Z',Read:seen}],unread:seen?0:1,has_more:false});
  if(path==='/api/console/notifications/42/read'){let body='';for await(const chunk of req)body+=chunk;seen=new URLSearchParams(body).get('read')==='true';res.writeHead(204);return res.end()}
  if(path==='/api/console/audit')return reply({items:[{ID:1,Source:'recovery',Actor:1,Action:'open',Target:'checkout:42',Outcome:'open',At:1800000000}],has_more:false});
  if(path==='/api/console/reservation-history')return reply({items:[{ID:1,Group:1,Panel:7,Inbound:13,Before:'reserved',State:'uncertain',At:'2026-12-18T00:00:00Z'}],has_more:false});
  if(path.startsWith('/api/console/evidence/'))return reply({items:[]});
  if(req.method==='POST'){calls.push(path);if(path==='/api/security/reauthenticate')return reply({});res.writeHead(204);return res.end()}
  if(path==='/api/recovery/overview')return reply({pending:1,processing:0,failed:0,reconciliation_required:1});
  if(path==='/api/recovery/operations'){
   const kind=url.searchParams.get('kind');return reply({items:[{Kind:kind,ID:42,State:kind==='notification'?'completed':'unknown',Customer:41,CustomerName:'U Kyaw',Panel:7,Inbound:13}],has_more:false})
  }
  if(path.endsWith('/history'))return reply([]);
  const m=path.match(/^\/api\/recovery\/operations\/([a-z_]+)\/(\d+)$/);
  if(m)return reply({kind:m[1],id:42,state:m[1]==='notification'?'completed':'unknown',classification:m[1]==='notification'?'delivery_recorded':'ambiguous_remote_mutation',emergency_stop:false,customer:41,panel:7,inbound:13,notification_category:'recovery',related_operation:m[1]==='notification'?{kind:'checkout',id:42}:null});
  if(path==='/api/recovery/audit')return reply({items:[{cursor:1,kind:'checkout',ref:42,actor:1,action:'open',reason:'evidence_missing',state:'open',at:1800000000,evidence:{type:'administrative_review',freshness:'not_authoritative'}}],has_more:false});
  if(path==='/api/allocation/decisions')return reply([{group_id:1,panel_id:7,inbound_id:13,created_at:'2026-12-18'}]);
  if(path==='/api/allocation/alerts')return reply([]);
  res.writeHead(404);return reply({});
 }
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^(?:[a-z0-9.-]+|flags\/[a-z]{2}\.svg)$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.svg')?'image/svg+xml':name.endsWith('.jpg')?'image/jpeg':'text/html');res.end(await readFile(new URL(name,root)))}catch{res.writeHead(404);res.end()}
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const profile=await mkdtemp(join(tmpdir(),'vpn-browser-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port,'browser unavailable');
 const target=await (await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject});
 let id=0;const pending=new Map(),errors=[];
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}}else if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails.text)};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>(await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true})).result.value;
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression+' BODY '+await evaluate('document.body.innerText')+' BELL '+await evaluate('document.querySelector("#notice").outerHTML')+' ERRORS '+JSON.stringify(errors))};
 await send('Runtime.enable');await send('Page.enable');
 for(const width of [360,768,1024,1440,1920]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#operations'});
  await wait("!!document.querySelector('.ops-metrics') && !!document.querySelector('#notice[data-count]')");
  for(const theme of ['light','dark']){
   await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
   assert(await evaluate("document.documentElement.dataset.theme==="+JSON.stringify(theme)),'theme');
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth && document.body.scrollWidth<=innerWidth"),'overflow '+width+' '+theme);
   assert(await evaluate("!!document.querySelector('.ops-metrics') && document.querySelector('#notice').getAttribute('aria-label').includes('unread')"),'metrics and bell');
   const contrast=await evaluate(`(()=>{const card=document.querySelector('.ops-metrics .ops-card'),text=card.querySelector('h3'),c=document.createElement('canvas').getContext('2d'),rgb=v=>{c.clearRect(0,0,1,1);c.fillStyle=v;c.fillRect(0,0,1,1);return [...c.getImageData(0,0,1,1).data]},lum=a=>a.slice(0,3).map(n=>{n/=255;return n<=.04045?n/12.92:((n+.055)/1.055)**2.4}).reduce((t,n,i)=>t+n*[.2126,.7152,.0722][i],0),a=lum(rgb(getComputedStyle(text).color)),b=lum(rgb(getComputedStyle(card).backgroundColor));return (Math.max(a,b)+.05)/(Math.min(a,b)+.05)})()`);
   assert(contrast>=4.5,'metric contrast '+width+' '+theme+' '+contrast);
   if([360,1440].includes(width)){const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'operations-'+width+'-'+theme+'.png'),Buffer.from(shot.data,'base64'))}
  }
  assert(await evaluate("document.querySelector('.ops-card button').textContent==='U Kyaw'"),'display name hierarchy');
  await evaluate("document.querySelector('.freshness-info summary').click()");
  await wait("!!document.querySelector('.freshness-info[open] .freshness-popover')");
  assert(await evaluate("document.querySelector('.freshness-popover').textContent.includes('Last successful refresh')"),'freshness details');
  await evaluate("document.querySelector('.freshness-info summary').click()");
  await evaluate("document.querySelector('.ops-card button').click()");
  await wait("!!document.querySelector('.ops-drawer[open] .ops-timeline')");
  assert(await evaluate("document.querySelector('.ops-drawer[open]').textContent.includes('uncertain') && ![...document.querySelectorAll('.ops-drawer[open] button')].some(b=>b.textContent.includes('Request controlled retry'))"),'ambiguous retry blocked');
  if(width===360){
   await evaluate("window.oldDrawer=document.querySelector('.ops-drawer[open]');[...document.querySelectorAll('.ops-drawer[open] button')].find(b=>b.textContent==='Save review').click()");
   await wait("!!document.querySelector('#dialog[open]')");
   await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
   await wait("!!document.querySelector('.ops-drawer[open] input[type=password]')");
   await evaluate("(()=>{const f=document.querySelector('.ops-drawer[open] input[type=password]').closest('form');f.querySelector('input[type=password]').value='synthetic-password';f.requestSubmit()})()");
   await wait("!window.oldDrawer.open && !!document.querySelector('.ops-drawer[open] .ops-timeline') && !document.querySelector('.ops-drawer[open] input[type=password]')");
  }
  await evaluate("document.querySelector('.ops-drawer[open] > button').click()");
  await wait("!document.querySelector('.ops-drawer[open]')");
  await evaluate("location.hash='#notifications'");
  await wait("!!document.querySelector('.ops-card') && document.querySelector('.ops-card').textContent.includes('notification')");
  await evaluate("document.querySelector('.ops-card button').click()");
  await wait("!![...document.querySelectorAll('.ops-drawer[open] button')].find(b=>b.textContent==='Mark read')");
  await evaluate("[...document.querySelectorAll('.ops-drawer[open] button')].find(b=>b.textContent==='Mark read').click()");
  await wait("document.querySelector('#notice')?.getAttribute('aria-label')==='Notifications'");
  await evaluate("[...document.querySelectorAll('.ops-drawer[open] button')].find(b=>b.textContent==='Mark unread').click()");
  await wait("!!document.querySelector('#notice[data-count]')");
  await evaluate("[...document.querySelectorAll('.ops-drawer[open] button')].find(b=>b.textContent==='Open related operation').click()");
  await wait("!!document.querySelector('.ops-drawer[open] .ops-timeline')");
  await evaluate("document.querySelector('.ops-drawer[open] > button').click();location.hash='#operations'");
  await wait("!!document.querySelector('.ops-tabs-host [data-tab=audit]')");
  if(width<=720)await evaluate("document.querySelector('.compact-tabs-more summary').click()");
  await evaluate("document.querySelector(innerWidth<=720?'.compact-tabs-menu [data-tab=audit]':'[role=tab][data-tab=audit]').click()");
  await wait("document.querySelector('.ops-body')?.textContent.includes('Authorized operational audit history')");
  if(width<=720){await evaluate("document.querySelector('.compact-tabs-more summary').click()");await wait("document.querySelector('.compact-tabs-more summary').textContent.includes('Audit')")}
  await evaluate("document.querySelector(innerWidth<=720?'.compact-tabs-menu [data-tab=allocation]':'[role=tab][data-tab=allocation]').click()");
  await evaluate("location.hash='#allocation'");

  await wait("document.querySelector('.ops-body')?.textContent.includes('Allocation decisions')");
  assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'allocation overflow');
 }
 revoked=true;await evaluate("window.dispatchEvent(new Event('focus'))");
 await wait("!document.querySelector('nav a[href=\"#operations\"]') && document.querySelector('#notice').hidden");
 assert.deepEqual(errors,[]);assert.deepEqual(calls,['/api/security/reauthenticate','/api/recovery/operations/checkout/42/review']);console.log('F06: five widths, themes, detail, ambiguous retry blocked, persistent read controls, links, allocation, revoked navigation and overflow passed');
}finally{
 ws?.close();child.kill();server.close();await new Promise(r=>child.exitCode!==null?r():child.once('exit',r));
 await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}

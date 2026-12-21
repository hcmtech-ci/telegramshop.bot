import {createServer} from 'node:http';
import {readFile,mkdtemp,rm,mkdir,writeFile} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const browser=process.env.CONSOLE_BROWSER;
if(!browser)throw Error('Set CONSOLE_BROWSER');
const preview=process.env.CONSOLE_PREVIEWS;
if(preview)await mkdir(preview,{recursive:true});
let saves=0,checks=0,revoked=false,unavailable=false;
const server=createServer(async(req,res)=>{
 const url=new URL(req.url,'http://localhost'),p=url.pathname;
 if(p.startsWith('/api/')){
  res.setHeader('Content-Type','application/json');
  if(p==='/api/console/session'){checks++;if(unavailable){res.writeHead(503);return res.end('{}')}if(revoked){res.writeHead(401);return res.end('{}')}return res.end(JSON.stringify({role:'owner',csrf:'synthetic',permissions:{panels:true,keys:true,customers:true,plans:true,owner:true}}))}
  if(req.method==='POST'&&p==='/api/panels'){saves++;await new Promise(r=>setTimeout(r,300));return res.end(JSON.stringify({id:1}))}
  const data=p==='/api/console/shop/groups'?{items:[{id:1,name:'Synthetic group',country_code:'SG'}]}:p==='/api/server-groups'?{groups:[]}:p==='/api/panels'?[]:p==='/api/capacity'?{panels:[]}:p==='/api/health/global'?{GlobalStop:false}:{};
  return res.end(JSON.stringify(data));
 }
 const name=p==='/console/'?'index.html':p.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{
  res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':'text/html');
  res.end(await readFile(new URL('./console-ui/'+name,import.meta.url)));
 }catch{res.writeHead(404);res.end()}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const profile=await mkdtemp(join(tmpdir(),'console-refresh-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port,'browser unavailable');
 const target=await (await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j});
 let id=0;const pending=new Map();
 ws.onmessage=e=>{const m=JSON.parse(e.data),p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value};
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression)};
 const shot=async name=>{if(preview){const s=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(preview,name+'.png'),Buffer.from(s.data,'base64'))}};
 await send('Page.enable');await send('Runtime.enable');
 await send('Emulation.setDeviceMetricsOverride',{width:1440,height:900,deviceScaleFactor:1,mobile:false});
 await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#panels'});
 await wait("!!document.querySelector('[aria-label=\"Add panel\"]')");
 await evaluate("document.querySelector('[aria-label=\"Add panel\"]').click()");
 await wait("!!document.querySelector('dialog[open] input[name=name]')");
 await evaluate("document.querySelector('dialog[open] input[name=name]').value='Synthetic panel'");
 await shot('panel-before-focus');
 const before=checks;
 await evaluate("window.dispatchEvent(new Event('focus'))");
 for(let i=0;i<100&&checks===before;i++)await new Promise(r=>setTimeout(r,100));
 await new Promise(r=>setTimeout(r,400));
 await shot('panel-after-focus');
 assert.equal(await evaluate("document.querySelector('dialog[open] input[name=name]')?.value"),'Synthetic panel','focus refresh closed or reset the form');
 await evaluate("(()=>{const d=document.querySelector('dialog[open]');d.querySelector('[name=management_url]').value='https://panel.example.test';d.querySelector('[name=vpn_host]').value='vpn.example.test';d.querySelector('[name=username]').value='fixture';d.querySelector('[name=credential]').value='synthetic-only';d.querySelector('form').requestSubmit()})()");
 await wait("!!document.querySelector('#dialog[open]')");
 const confirmationCheck=checks;unavailable=true;
 await evaluate("window.dispatchEvent(new Event('focus'))");
 for(let i=0;i<100&&checks===confirmationCheck;i++)await new Promise(r=>setTimeout(r,100));
 await new Promise(r=>setTimeout(r,200));
 assert.equal(await evaluate("!!document.querySelector('#dialog[open]')"),true,'temporary outage closed confirmation');
 unavailable=false;
 const healthyCheck=checks;
 await evaluate("window.dispatchEvent(new Event('focus'))");
 for(let i=0;i<100&&checks===healthyCheck;i++)await new Promise(r=>setTimeout(r,100));
 await new Promise(r=>setTimeout(r,200));
 assert.equal(await evaluate("!!document.querySelector('#dialog[open]')"),true,'refresh closed confirmation');
 await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
 await new Promise(r=>setTimeout(r,100));
 await evaluate("window.dispatchEvent(new Event('focus'))");
 await wait("!document.querySelector('.vpn-drawer[open]')");
 assert.equal(saves,1,'save must complete exactly once');
 // Ordinary focus checks must preserve drafts in other shared forms and settings.
 for(const [route,buttonLabel,fieldSelector] of [
  ['groups','Add group','input[name=display_name]'],
  ['plans','Add plan','input[name=name]'],
  ['telegram','Edit bot settings','input[name=reminder_minutes]']
 ]){
  await evaluate("location.hash="+JSON.stringify(route));
  const selector=buttonLabel==='Edit bot settings'
   ? "document.querySelector('.compact-settings-row strong')?.textContent==='Telegram Bot'?document.querySelector('.compact-settings-row'):null"
   : "document.querySelector('[aria-label="+JSON.stringify(buttonLabel)+"]')";
  await wait("!!("+selector+")");
  await evaluate("("+selector+").click()");
  await wait("!!document.querySelector('dialog[open] "+fieldSelector+"')");
  const field="document.querySelector('dialog[open] "+fieldSelector+"')";
  await evaluate("window.savedDraft="+field+";window.savedDraft.value="+(route==='telegram'?"42":"'Synthetic draft'"));
  const count=checks;
  await evaluate("window.dispatchEvent(new Event('focus'))");
  for(let i=0;i<100&&checks===count;i++)await new Promise(r=>setTimeout(r,100));
  await new Promise(r=>setTimeout(r,200));
  assert.equal(await evaluate(field+"===window.savedDraft"),true,route+' form replaced');
  assert.equal(await evaluate(field+".value"),route==='telegram'?'42':'Synthetic draft',route+' draft lost');
  await evaluate("document.querySelector('dialog[open]').close('cancel')");
 }
 await evaluate("location.hash='panels'");
 await wait("!!document.querySelector('[aria-label=\"Add panel\"]')");
 revoked=true;await evaluate("window.dispatchEvent(new Event('focus'))");
 await wait("document.querySelector('main h1')?.textContent==='Admin sign in'");
 console.log('Panel form survives session refresh; save completes once; revoked sessions sign out.');
}finally{ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200})}
import {createServer} from 'node:http';
import {readFile,writeFile,mkdir,mkdtemp,rm} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const browser=process.env.CONSOLE_BROWSER, output=process.env.CONSOLE_PREVIEWS;
if(!browser||!output)throw Error('Set CONSOLE_BROWSER and CONSOLE_PREVIEWS');
await mkdir(output,{recursive:true});
const permissions=Object.fromEntries(['owner','customers','keys','renewals','panels','plans','payments','wallet','monitoring','security','support','templates'].map(k=>[k,true]));
const fixtures={
 '/api/console/session':{role:'owner',permissions,csrf:'fixture'},
 '/api/console/build':{version:'v1.0.0_hcm'},
 '/api/console/releases':{current:'v1.0.0_hcm',latest:'v1.0.1_hcm',state:'available',checked:1700000000,notes:'Synthetic release notes'},
 '/api/console/releases/worker':{ready:false},
 '/api/console/profile':{username:'fixture-owner',display_name:'Synthetic Owner',role:'owner',has_avatar:false},
 '/api/console/system-settings':{timezone:'Asia/Yangon',backup_schedule:'manual',backup_retention:30},
 '/api/health/global':{GlobalStop:false,StopRevision:3}
};
let workerReady=false, progress={state:'idle'}, calls=[];
const server=createServer(async(req,res)=>{
 const path=new URL(req.url,'http://localhost').pathname;res.setHeader('Cache-Control','no-store');
 if(path.startsWith('/api/')){if(req.method==='POST'){let body='';for await(const chunk of req)body+=chunk;calls.push(path);if(path==='/api/console/releases/job'){const form=new URLSearchParams(body);progress={state:'completed',version:form.get('version'),previous:form.get('action')==='update'?'v1.0.0_hcm':''};res.writeHead(202);return res.end()}if(path==='/api/security/reauthenticate'||path==='/api/console/releases/settings'){res.writeHead(204);return res.end()}}if(path==='/api/console/releases/worker'){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify({ready:workerReady,progress}))}if(path==='/api/console/releases/settings'){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify({automatic_check:true,notify_owner:true,channel:'stable',schedule:'manual'}))}if(path==='/api/console/releases/history'){res.setHeader('Content-Type','application/json');return res.end('[]')}if(path==='/api/console/releases/check'){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify(fixtures['/api/console/releases']))}res.setHeader('Content-Type','application/json');if(path in fixtures)return res.end(JSON.stringify(fixtures[path]));res.writeHead(404);return res.end('{}')}
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.jpg')?'image/jpeg':'text/html');res.end(await readFile(new URL('./console-ui/'+name,import.meta.url)))}catch{res.writeHead(404);res.end()}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const profile=await mkdtemp(join(tmpdir(),'hcm-release-browser-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port,'Browser debugging unavailable');
 const target=await (await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j});
 let id=0;const pending=new Map(),errors=[];
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}}else if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails.text)};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>(await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true})).result.value;
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression)};
 const shot=async name=>{const s=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,name+'.png'),Buffer.from(s.data,'base64'))};
 await send('Runtime.enable');await send('Page.enable');
 for(const width of [320,360,390,768,1440]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<=540});
  await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#settings'});
  await wait("!!document.querySelector('#build-version')?.textContent.includes('v1.0.0')");
  for(const theme of ['light','dark']){
   await evaluate("document.documentElement.dataset.theme="+JSON.stringify(theme));
   await evaluate("document.querySelector('#build-version').click()");
   await wait("!!document.querySelector('.release-dialog[open] .release-badge')");
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'Update overflow');
   assert(await evaluate("(()=>{const a=[...document.querySelector('header').children].filter(n=>n.getClientRects().length&&getComputedStyle(n).display!=='none').map(n=>n.getBoundingClientRect()).filter(r=>r.width>0);return a.every((r,i)=>r.left>=0&&r.right<=innerWidth&&(i===0||r.left>=a[i-1].right-1))})()"),'Header overlap');
   assert(await evaluate("document.querySelectorAll('.update-toolbar button').length===6 && [...document.querySelectorAll('.update-toolbar button')].every(b=>!!b.getAttribute('aria-label'))"),'Icon toolbar');
   await shot('software-update-'+width+'-'+theme);
   await evaluate("document.querySelector('.release-dialog[open]').close()");
   await evaluate("document.querySelector('#stop-status').click()");
   await wait("!!document.querySelector('.release-dialog[open] textarea')");
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'Stop overflow');
   await shot('emergency-stop-'+width+'-'+theme);
   await evaluate("document.querySelector('.release-dialog[open]').close()");
   await evaluate("location.hash='profile'");
   await wait("[...document.querySelectorAll('button')].some(b=>b.textContent.includes('Edit profile'))");
   await evaluate("[...document.querySelectorAll('button')].find(b=>b.textContent.includes('Edit profile')).click()");
   await wait("!!document.querySelector('dialog[open] .profile-crop input[type=file]')");
   await evaluate("(async()=>{const c=document.createElement('canvas');c.width=320;c.height=240;const x=c.getContext('2d');const g=x.createLinearGradient(0,0,320,240);g.addColorStop(0,'#08293b');g.addColorStop(1,'#00c8b4');x.fillStyle=g;x.fillRect(0,0,320,240);x.fillStyle='#ffffff';x.font='bold 64px sans-serif';x.textAlign='center';x.textBaseline='middle';x.fillText('HCM',160,120);const blob=await new Promise(r=>c.toBlob(r,'image/png'));const dt=new DataTransfer();dt.items.add(new File([blob],'synthetic-profile.png',{type:'image/png'}));const f=document.querySelector('.profile-crop input[type=file]');f.files=dt.files;f.dispatchEvent(new Event('change'));})()");
   await wait("document.querySelector('.profile-crop')?.textContent.includes('synthetic-profile.png')");
   await wait("document.querySelector('.profile-crop [role=status]')?.textContent.includes('Preview ready')");
   await shot('profile-crop-'+width+'-'+theme);
   await evaluate("[...document.querySelectorAll('.profile-crop button')].find(b=>b.textContent.includes('Crop image')).click()");
   await wait("!!document.querySelector('.profile-crop-dialog[open]')");
   await evaluate("[...document.querySelectorAll('.profile-crop-dialog button')].find(b=>b.textContent.includes('Rotate')).click();[...document.querySelectorAll('.profile-crop-dialog button')].find(b=>b.textContent.includes('Reset crop')).click()");
   await shot('crop-dialog-'+width+'-'+theme);
   await evaluate("[...document.querySelectorAll('.profile-crop-dialog button')].find(b=>b.textContent.includes('Apply crop')).click()");
   await evaluate("document.querySelector('dialog[open]').close();location.hash='settings'");
   await wait("!!document.querySelector('#build-version')?.textContent.includes('v1.0.0')");
  }
 }
 workerReady=true;
 await evaluate("document.querySelector('#build-version').click()");
 await wait("!!document.querySelector('.update-center .update-tool:not(:disabled)[aria-label=\"Update now\"]')");
 const tool=label=>"document.querySelector('.update-center button[aria-label="+JSON.stringify(label)+"]').click()";
 await evaluate(tool('Check updates'));await wait("!document.querySelector('.update-center button[aria-label=\"Check updates\"]').disabled");
 await evaluate(tool('Settings'));await wait("!![...document.querySelectorAll('dialog[open] h2')].find(n=>n.textContent==='Update settings')");
 await evaluate("[...document.querySelectorAll('dialog[open] button')].find(b=>b.textContent.includes('Save')).click()");
 await wait("!![...document.querySelectorAll('dialog[open] h2')].find(n=>n.textContent==='Verify your session')");
 await evaluate("(()=>{const f=[...document.querySelectorAll('dialog[open] form')].find(f=>f.querySelector('input[type=password]'));f.querySelector('input[type=password]').value='synthetic-password';f.requestSubmit()})()");
 await wait("![...document.querySelectorAll('dialog[open] h2')].some(n=>n.textContent==='Update settings')");
 await evaluate(tool('History'));await wait("!![...document.querySelectorAll('dialog[open] h2')].find(n=>n.textContent==='Update history')");
 await evaluate("[...document.querySelectorAll('dialog[open]')].find(d=>d.querySelector('h2')?.textContent==='Update history').close()");
 await evaluate(tool('System information'));await wait("!![...document.querySelectorAll('dialog[open] h2')].find(n=>n.textContent==='System information')");
 await evaluate("[...document.querySelectorAll('dialog[open]')].find(d=>d.querySelector('h2')?.textContent==='System information').close()");
 for(const label of ['Update now','Rollback']){
  await evaluate(tool(label));await wait("document.querySelector('#dialog').open");
  await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
  await wait("!![...document.querySelectorAll('dialog[open] h2')].find(n=>n.textContent==='Verify your session')");
  await evaluate("(()=>{const f=[...document.querySelectorAll('dialog[open] form')].find(f=>f.querySelector('input[type=password]'));f.querySelector('input[type=password]').value='synthetic-password';f.requestSubmit()})()");
  await new Promise(r=>setTimeout(r,4500));
 }
 assert.equal(calls.filter(p=>p==='/api/console/releases/job').length,2,'Update and rollback requests');
 assert(calls.includes('/api/console/releases/check')&&calls.includes('/api/console/releases/settings'),'Check and settings requests');
 await evaluate("document.querySelector('.update-center').close()");
 assert.deepEqual(errors,[]);
 console.log('Release dialogs: 5 widths × 2 themes passed');
}finally{ws?.close();child.kill();server.close();await new Promise(r=>setTimeout(r,500));await rm(profile,{recursive:true,force:true,maxRetries:5})}

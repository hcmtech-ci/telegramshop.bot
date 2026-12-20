// Synthetic, local-only browser checks for F07.
import {createServer} from 'node:http';
import {readFile,writeFile,mkdir,mkdtemp,rm} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const browser=process.env.CONSOLE_BROWSER,output=process.env.CONSOLE_PREVIEWS;
if(!browser||!output)throw Error('Set CONSOLE_BROWSER and CONSOLE_PREVIEWS');
await mkdir(output,{recursive:true});
const permissions=Object.fromEntries(['customers','keys','renewals','panels','plans','payments','wallet','monitoring','owner','security','support','templates'].map(k=>[k,true]));
const data={
 '/api/console/session':{role:'owner',permissions,csrf:'synthetic'},
 '/api/console/system-settings':{timezone:'Asia/Yangon',backup_schedule:'manual',backup_retention:30},
 '/api/console/profile':{username:'fixture-owner',display_name:'HCM Owner',role:'owner',has_avatar:false,factor:false,required:false},
 '/api/console/admins':{accounts:[{id:1,username:'fixture-owner',role:'owner',active:true,telegram_id:0,permissions:{}},{id:2,username:'fixture-admin',role:'admin',active:true,telegram_id:123,permissions:{}}],permissions:['customers','payments','wallet']},
 '/api/console/security':{events:[{action:'login_succeeded',at:1700000000}],factor:false,required:false,require_admin_totp:false},
 '/api/console/support':[{customer_id:123,name:'နမူနာ',unread:true}],
 '/api/console/templates':[{key:'welcome',body:'မင်္ဂလာပါ {customer_name}',fields:['customer_name'],revision:0}],
 '/api/console/communication':{bot_configured:true},
 '/api/console/bot-settings':{configured:true,enabled:true,reminder_minutes:15,low_quota_percent:10,revision:1,restart_required:false},
 '/api/console/backups':{available:true,records:[{kind:'scheduled',reference:'abc123',size:12345,modified:1700000000}],delivery:'unavailable'},
 '/api/health/global':{GlobalStop:false}
};
const server=createServer(async(req,res)=>{
 res.setHeader('Cache-Control','no-store');
 const path=new URL(req.url,'http://localhost').pathname;
 if(path.startsWith('/api/')){res.setHeader('Content-Type','application/json');if(Object.hasOwn(data,path))return res.end(JSON.stringify(data[path]));res.writeHead(404);return res.end('{}')}
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.jpg')?'image/jpeg':name.endsWith('.svg')?'image/svg+xml':'text/html');res.end(await readFile(new URL('./console-ui/'+name,import.meta.url)))}catch{res.writeHead(404);res.end()}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const profile=await mkdtemp(join(tmpdir(),'hcm-f07-browser-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;
try{
 let port;
 for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port,'browser debugging port unavailable');
 const target=await (await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j});
 let id=0;const pending=new Map(),errors=[];
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}}else if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails.text)};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>{const v=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});return v.result.value};
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression)};
 await send('Runtime.enable');await send('Page.enable');
 const base='http://127.0.0.1:'+server.address().port;
 for(const width of [360,768,1024,1440,1920]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width===360});
  await send('Page.navigate',{url:base+'/console/#settings'});await wait("document.querySelector('.system-workspace')?.textContent.includes('General settings')");
  assert(await evaluate("document.querySelectorAll('.compact-settings-grid .compact-settings-group').length===2 && document.querySelectorAll('.compact-settings-row').length>=5 && !!document.querySelector('.compact-settings-row .compact-settings-icon')"),'current CompactSettingsList rendered');
  for(const theme of ['light','dark']){
   await evaluate("document.documentElement.dataset.theme="+JSON.stringify(theme));
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'horizontal overflow '+width+' '+theme);
   if([360,1440].includes(width)){const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'f07-settings-'+width+'-'+theme+'.png'),Buffer.from(shot.data,'base64'))}
  }
  for(const [page,text] of [['profile','Edit profile'],['admins','fixture-admin'],['security','Enable TOTP'],['support','နမူနာ'],['telegram','Telegram Bot'],['templates','welcome'],['backup','Protected restore']]){
   await evaluate("location.hash="+JSON.stringify(page));await wait("document.querySelector('.system-workspace')?.textContent.includes("+JSON.stringify(text)+")");
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'overflow '+page+' '+width);
   if(page==='telegram'){
    await evaluate("document.querySelector('.compact-settings-row').click()");
    await wait("!!document.querySelector('dialog[open] input[name=token]')");
    assert(await evaluate("document.querySelector('dialog[open] input[name=token]').type==='password' && document.querySelector('dialog[open] input[name=token]').value===''"),'write-only token field');
    await evaluate("document.querySelector('dialog[open]').close()");
   }
  }
 }
 assert.deepEqual(errors,[],'browser exceptions');
 console.log('F07 synthetic browser checks passed at 360, 768, 1024, 1440, 1920px; light/dark.');
}finally{ws?.close();child.kill();server.close();await new Promise(r=>setTimeout(r,500));await rm(profile,{recursive:true,force:true,maxRetries:5})}

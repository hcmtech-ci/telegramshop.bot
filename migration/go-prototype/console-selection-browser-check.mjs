import {createServer} from 'node:http';
import {readFile,mkdtemp,rm,mkdir,writeFile} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';
const browser=process.env.CONSOLE_BROWSER,output=process.env.CONSOLE_PREVIEWS;
if(!browser||!output)throw Error('Set CONSOLE_BROWSER and CONSOLE_PREVIEWS');
await mkdir(output,{recursive:true});
const permissions=Object.fromEntries(['panels','keys','customers','plans','payments','wallet','renewals','owner','security','monitoring'].map(k=>[k,true]));
const fixtures={
 '/api/transfers/capabilities':{execution_enabled:false}, '/api/transfers/reviews':[],
 '/api/panels/1':{panel:{id:1,name:'Singapore 01',enabled:true},name:'Singapore 01',management_url:'https://panel.example.test',vpn_host:'vpn.example.test',auth_method:'session',username:'fixture',revision:'synthetic'},
 '/api/panels/1/allocation-status':{mode:'active',priority:10,health:'reachable',availability:'available',capacity:{max_panel_clients:85}},
 '/api/panels/1/capacity-alert-settings':[{inbound_id:0,warning_clients:70,cooldown_seconds:900}],
 '/api/panels/1/group':{stable_id:'sg'},
 '/api/panels/1/sync-status':{settings:{status:'completed'},evidence:{fresh:false}},
 '/api/panels/1/sync-history':[],
 '/api/health/1':{Fresh:false},

 '/api/console/admins':{accounts:[{id:2,username:'fixture-admin',role:'admin',active:true,telegram_id:0,permissions:{}}],permissions:['customers','wallet']},
 '/api/console/security':{events:[],factor:false,required:false,require_admin_totp:false},
 '/api/console/templates':[{key:'welcome',body:'Hello {customer_name}',fields:['customer_name'],revision:0}],
 '/api/console/shop/wallet':{items:[{id:41,name:'Synthetic Customer',balance_mmk:'12000'}],total:1,limit:25,offset:0},
 '/api/console/shop/customers':{items:[{id:41,name:'Synthetic Customer',balance_mmk:'12000',key_count:1,status:'active'}],total:1,limit:25,offset:0},
 '/api/console/shop/keys':{items:[{id:11,kind:'o',plan:'Standard',status:'completed'}],total:1},
 '/api/console/shop/plans':{items:[{id:1,group_id:1,name:'Standard',code:'standard',quota_gb:'20',validity_days:30,price_mmk:'3000',device_limit:2,active:1}],total:1},
 '/api/console/shop/accounts':{items:[{id:1,name:'Synthetic KBZPay',account_number:'000000000',instructions:'Test only',active:1}],total:1},
 '/api/console/shop/topups':{items:[{id:1,customer_name:'Synthetic Customer',amount_mmk:'3000',status:'pending'}],total:1},
 '/api/console/shop/renewals':{items:[{id:2,customer_name:'Synthetic Customer',plan:'Standard',amount_mmk:'3000',duration_days:30,status:'pending',key_kind:'o',key_id:11}],total:1},

 '/api/recovery/overview':{pending:0,processing:0,failed:0,needs_reconciliation:0}, '/api/recovery/operations':{items:[],has_more:false}, '/api/console/notifications':{items:[],unread:0},
 '/api/console/session':{role:'owner',csrf:'synthetic',permissions},
 '/api/server-groups':{groups:[{id:1,stable_id:'sg',display_name:'Singapore Servers',country_code:'SG',status:'active',priority:10,panels:[{id:1,name:'Singapore 01',enabled:true}]}]},
 '/api/panels':[{id:1,name:'Singapore 01',enabled:true}], '/api/capacity':{panels:[]}, '/api/health/global':{GlobalStop:false},
 '/api/console/shop/groups':{items:[{id:1,name:'Singapore',country_code:'SG',status:'active'}]},
 '/api/console/bot-settings':{configured:true,enabled:true,reminder_minutes:15,low_quota_percent:10,revision:1},
 '/api/console/profile':{username:'fixture-owner',display_name:'Synthetic Owner',role:'owner',has_avatar:false,factor:false,required:false},
 '/api/console/system-settings':{timezone:'Asia/Yangon'},
};
const server=createServer(async(req,res)=>{
 const p=new URL(req.url,'http://localhost').pathname;res.setHeader('Cache-Control','no-store');
 if(p.startsWith('/api/')){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify(fixtures[p]??{items:[],total:0,limit:25,offset:0}))}
 const name=p==='/console/'?'index.html':p.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.jpg')?'image/jpeg':'text/html');const bytes=await readFile(new URL('./console-ui/'+name,import.meta.url));res.end(name==='index.html'&&process.env.CONSOLE_BEFORE?bytes.toString().replace('<link rel="stylesheet" href="admin-form-dialog.css">',''):bytes)}catch{res.writeHead(404);res.end()}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const profile=await mkdtemp(join(tmpdir(),'admin-popup-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port);const target=await(await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j});
 let id=0;const pending=new Map();
 ws.onmessage=e=>{const m=JSON.parse(e.data),p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value};
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timeout '+expression)};
 await send('Page.enable');await send('Runtime.enable');
 const base='http://127.0.0.1:'+server.address().port+'/console/';

 const clickExpr=label=>label.startsWith('@')?'document.querySelector('+JSON.stringify('[aria-label="'+label.slice(1)+'"]')+')':label.startsWith('~')?'[...document.querySelectorAll(".compact-settings-row")].find(b=>b.querySelector("strong")?.textContent==='+JSON.stringify(label.slice(1))+')':'[...document.querySelectorAll("button,summary")].find(b=>b.textContent.trim()==='+JSON.stringify(label)+')';
 const routes=['overview','groups','panels','inbounds','clients','customers','plans','orders','renewals','redeem','wallet','topups','transactions','accounts','health','sync','transfers','operations','allocation','notifications','telegram','support','templates','backup','admins','security','profile','features','settings'];
 let routeChecks=0;
 for(const width of [360,768,1440])for(const theme of ['light','dark']){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width===360});
  for(const route of routes){await send('Page.navigate',{url:base+'#'+route});await wait('!!document.querySelector("main h1") && location.hash==='+JSON.stringify('#'+route));await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));await wait('!!document.querySelector("[data-selection-tone]")');assert(await evaluate('document.documentElement.scrollWidth<=innerWidth+1'),'route overflow '+route+' '+width);routeChecks++}
 }
 console.log('Admin route layout checks: '+routeChecks);
 const scenarios=[
  ['customers',['Synthetic Customer','Keys','Free renewal'],'renewal'],
  ['plans',['@Add plan'],'plan'],
  ['panels',['@Add panel'],'panel'],
  ['admins',['Permissions'],'permissions'],
  ['operations',[],'operations'],
  ['settings',['~General settings'],'settings'],
  ['overview',['!appearance'],'appearance']
 ];
 for(const width of [360,768,1440])for(const theme of ['light','dark']){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width===360});
  for(const [route,steps,name] of scenarios){
   await send('Page.navigate',{url:base+'#'+route});
   await wait('!!document.querySelector("main h1") && location.hash==='+JSON.stringify('#'+route));
   await evaluate("document.documentElement.dataset.theme="+JSON.stringify(theme));
   for(const step of steps){if(step==='!appearance'){await evaluate('document.getElementById("appearance-open").click()');continue}const expr=clickExpr(step);await wait('!!('+expr+')');await evaluate('('+expr+').click()')}
   if(name==='appearance')await wait('!!document.querySelector("#appearance[open]")');else if(steps.length)await wait('!!document.querySelector("dialog[open] form")');
   await wait('!!document.querySelector("[data-selection-tone]")');
   if(name==='permissions'){await evaluate("document.querySelector('dialog[open] input[type=checkbox]').click()")} 
   if(name==='renewal'){
    await wait('!!document.querySelector(".free-renewal-segments input[value=add]")');
    await evaluate('document.querySelector(".free-renewal-segments input[value=add]").click()');
    await wait('!!document.querySelector(".free-renewal-segments input[value=add]:checked")');
    const tones=await evaluate('[...document.querySelectorAll(".free-renewal-segments label")].map(l=>[l.textContent.trim(),l.dataset.selectionTone])');
    assert(tones.some(([t,c])=>t==='Add'&&c==='green'));assert(tones.some(([t,c])=>t==='Replace'&&c==='amber'));
   }
   if(name==='plan'){
    await wait('!!document.querySelector("dialog[open] select option")');
    const purple=await evaluate('[...document.querySelectorAll("dialog[open] option")].some(o=>o.dataset.selectionTone==="purple")');assert(purple);await evaluate("(()=>{const s=[...document.querySelectorAll('dialog[open] select')].find(s=>[...s.options].some(o=>o.textContent==='Unlimited'));s.value='true';s.dispatchEvent(new Event('change',{bubbles:true}))})()");await wait('!!document.querySelector("select[data-selection-tone=purple]")');
   }
   assert(await evaluate('([...document.querySelectorAll("dialog[open]")].every(d=>d.scrollWidth<=d.clientWidth+1))'),'dialog clipping '+name+' '+width);
   const layout=await evaluate('({width:document.documentElement.scrollWidth,viewport:innerWidth,tones:[...new Set([...document.querySelectorAll("[data-selection-tone]")].map(n=>n.dataset.selectionTone))]})');
   assert(layout.width<=width+1,'overflow '+name+' '+width);assert(layout.tones.length);
   const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,name+'--'+width+'--'+theme+'.png'),Buffer.from(shot.data,'base64'));
   if(steps.length){
    await evaluate("window.dispatchEvent(new Event('focus'))");await new Promise(r=>setTimeout(r,100));
    assert(await evaluate('!!document.querySelector("dialog[open] form")'),'refresh closed '+name);
   }
   await evaluate("[...document.querySelectorAll('dialog[open]')].reverse().forEach(d=>d.close('cancel'))");
  }
 }
 console.log('Selection checks passed: '+scenarios.length+' screens × 3 widths × 2 themes.');
}finally{ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200})}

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

 '/api/console/session':{role:'owner',csrf:'synthetic',permissions},
 '/api/server-groups':{groups:[{id:1,stable_id:'sg',display_name:'Singapore Servers',country_code:'SG',status:'active',priority:10,panels:[{id:1,name:'Singapore 01',enabled:true}]}]},
 '/api/panels':[{id:1,name:'Singapore 01',enabled:true}], '/api/capacity':{panels:[]}, '/api/health/global':{GlobalStop:false},
 '/api/console/shop/groups':{items:[{id:1,name:'Singapore',country_code:'SG',status:'active'}]},
 '/api/console/bot-settings':{configured:true,enabled:true,reminder_minutes:15,low_quota_percent:10,revision:1},
 '/api/console/profile':{username:'fixture-owner',display_name:'Synthetic Owner',role:'owner',has_avatar:false,factor:false,required:false},
 '/api/console/system-settings':{timezone:'Asia/Yangon'},
};
fixtures['/api/console/system-audit']=[{action:'profile_updated',target:'self',actor_id:1,at:1797680000},{action:'settings_updated',target:'timezone',actor_id:1,at:1797679900}];
fixtures['/api/console/audit']={items:[{Action:'support_read',Outcome:'completed',Actor:'Actor 1',Source:'recovery',Target:'Synthetic record',At:1797680000}],has_more:false};
fixtures['/api/console/shop/wallet']={items:[{id:41,name:'Synthetic Customer',balance_mmk:'12000'},{id:42,name:'Synthetic Customer With A Very Long Name မြန်မာအမည် '.repeat(3),balance_mmk:'50000'}],total:2,limit:25,offset:0};
fixtures['/api/console/templates']=[
 {key:'welcome',body:'မင်္ဂလာပါ {customer_name}',fields:['customer_name'],revision:1},
 {key:'renewal',body:'သက်တမ်းတိုးပြီးပါပြီ',fields:[],revision:2},
 {key:'notice',body:'Synthetic long message '.repeat(25),fields:[],revision:3}];
fixtures['/api/console/templates/preview']={preview:'မင်္ဂလာပါ Synthetic Customer'};
fixtures['/api/console/support']=[{customer_id:41,name:'Synthetic Customer',unread:true}];
fixtures['/api/console/support/41']=[{id:1,direction:'incoming',delivery:'received',body:'Synthetic support message',at:'2026-12-19 12:30',kind:'text',actor:'Customer',role:''}];
fixtures['/api/console/notifications']={items:[{ID:5,State:'pending',Read:false}],unread:1,has_more:false};
fixtures['/api/recovery/operations/notification/5']={state:'pending',customer:41,panel:1,inbound:2,classification:'delivery_pending',emergency_stop:false,notification_category:'warning',notification_created_at:1797680000};
fixtures['/api/console/evidence/notification/5']={items:[{State:'completed',At:1797680000,Source:'notification created'}]};
fixtures['/api/recovery/overview']={pending:0,processing:0,failed:0,needs_reconciliation:0};
fixtures['/api/recovery/operations']={items:[],has_more:false};

let authenticated=false,factorRequired=true,limited=false,unavailable=false;
const writes=[];
const server=createServer(async(req,res)=>{
 const path=new URL(req.url,'http://localhost').pathname;
 res.setHeader('Cache-Control','no-store');
 const json=(value,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(value))};
 if(path==='/login'){
  let body='';for await(const chunk of req)body+=chunk;
  if(!body.includes('fixture-password')||(factorRequired&&!body.includes('123456')))return json({},401);
  authenticated=true;return json({});
 }
 if(path==='/logout'){authenticated=false;return json({})}
 if(path.startsWith('/api/')){
  if(!authenticated)return json({},401);
  if(path==='/api/console/session')return json({role:limited?'admin':'owner',csrf:'synthetic',permissions:limited?{customers:true}:permissions});
  if(path==='/api/security/reauthenticate'){
   let body='';for await(const chunk of req)body+=chunk;
   return new URLSearchParams(body).get('password')==='fixture-password'?json({}):json({},401);
  }
  if(req.method!=='GET'){writes.push(path);return json({id:1})}
  if(unavailable&&path==='/api/console/support')return json({},503);
  return json(fixtures[path]??{items:[],total:0,limit:25,offset:0});
 }
 if(/^\/console\/flags\/[a-z]{2}\.svg$/.test(path)){
  try{res.setHeader('Content-Type','image/svg+xml');return res.end(await readFile(new URL('./console-ui/'+path.replace('/console/',''),import.meta.url)))}catch{res.writeHead(404);return res.end()}
 }
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.jpg')?'image/jpeg':'text/html');res.end(await readFile(new URL('./console-ui/'+name,import.meta.url)))}catch{res.writeHead(404);res.end()}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const profile=await mkdtemp(join(tmpdir(),'hcm-final-audit-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;const results=[],failures=[],accessibilityFindings=[],actionInventory=[];
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port,'browser unavailable');
 const target=await(await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j});
 let id=0;const pending=new Map();
 ws.onmessage=e=>{const m=JSON.parse(e.data),q=pending.get(m.id);if(q){pending.delete(m.id);m.error?q.reject(m.error):q.resolve(m.result)}};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id,t=setTimeout(()=>{pending.delete(n);reject(Error('CDP timeout '+method))},20000);pending.set(n,{resolve:r=>{clearTimeout(t);resolve(r)},reject:e=>{clearTimeout(t);reject(e)}});ws.send(JSON.stringify({id:n,method,params}))});
 const ev=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value};
 const wait=async expression=>{for(let i=0;i<100;i++){if(await ev(expression))return;await new Promise(r=>setTimeout(r,80))}throw Error('Timeout '+expression)};
 const key=async(k,code=k)=>{const vk={Escape:27,Tab:9,Enter:13}[k]||0;await send('Input.dispatchKeyEvent',{type:'keyDown',key:k,code,windowsVirtualKeyCode:vk,nativeVirtualKeyCode:vk});await send('Input.dispatchKeyEvent',{type:'keyUp',key:k,code,windowsVirtualKeyCode:vk,nativeVirtualKeyCode:vk})};
 const click=async expr=>{const pt=await ev('(()=>{const n='+expr+';if(!n)return null;n.scrollIntoView({block:"center"});const r=n.getBoundingClientRect();return [r.x+r.width/2,r.y+r.height/2]})()');assert(pt,'missing click target');await send('Input.dispatchMouseEvent',{type:'mousePressed',x:pt[0],y:pt[1],button:'left',clickCount:1});await send('Input.dispatchMouseEvent',{type:'mouseReleased',x:pt[0],y:pt[1],button:'left',clickCount:1})};
 const base='http://127.0.0.1:'+server.address().port+'/console/';
 const shot=async(name,width,theme)=>{if(process.env.CONSOLE_AUDIT_SCAN_ONLY||process.env.CONSOLE_NO_SHOTS||![360,768,1440,1920].includes(width))return;const s=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,name+'--'+width+'--'+theme+'.png'),Buffer.from(s.data,'base64'))};
 const routes=['overview','groups','panels','inbounds','clients','customers','plans','orders','renewals','redeem','wallet','topups','transactions','accounts','health','sync','transfers','operations','allocation','notifications','telegram','support','templates','backup','admins','security','profile','features','settings'];
 const layout=async()=>ev('(()=>{const d=[...document.querySelectorAll("dialog[open]")].at(-1),r=d?.getBoundingClientRect();return {page:document.documentElement.scrollWidth,dialog:d?d.scrollWidth-d.clientWidth:0,bounds:r?[r.left,r.right,r.top,r.bottom]:null}})()');
 const checkLayout=async(width,tag)=>{const l=await layout();assert(l.page<=width+1&&l.dialog<=1,tag+' overflow '+JSON.stringify(l));if(l.bounds)assert(l.bounds[0]>=-1&&l.bounds[1]<=width+1&&l.bounds[2]>=-1&&l.bounds[3]<=901,tag+' bounds '+JSON.stringify(l))};
 const record=async(name,fn)=>{try{await fn();results.push(name)}catch(e){failures.push({name,error:String(e.message||e)});console.log('FAIL',name,String(e.message||e).slice(0,160));
  await ev('[...document.querySelectorAll("dialog[open]")].reverse().forEach(d=>d.close("cancel"))');await new Promise(r=>setTimeout(r,60));
 }};
 await send('Page.enable');await send('Runtime.enable');
 for(const width of (process.env.CONSOLE_AUDIT_WIDTHS?process.env.CONSOLE_AUDIT_WIDTHS.split(',').map(Number):[360,390,768,1024,1440,1920]))for(const theme of ['light','dark']){
  console.log('Audit',width,theme);
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<=390});
  authenticated=false;limited=false;factorRequired=true;unavailable=false;
  await send('Page.navigate',{url:'about:blank'});await send('Page.navigate',{url:base});
  await wait('!!document.querySelector(".signin-form")');
  await ev('document.querySelector("#theme").value='+JSON.stringify(theme)+';document.querySelector("#theme").dispatchEvent(new Event("change"))');
  await record('login/'+width+'/'+theme,async()=>{
   assert(await ev('getComputedStyle(document.querySelector("header")).display==="none" && !document.querySelector("#sidebar a")'));
   await checkLayout(width,'login');await shot('login',width,theme);
   await key('Tab','Tab');assert(await ev('document.activeElement!==document.body'));
   await ev('document.querySelector("#signin-username").value="fixture";document.querySelector("#signin-password").value="fixture-password";document.querySelector("#signin-factor").value="000000"');
   await click('document.querySelector(".signin-form button[type=submit]")');await wait('!!document.querySelector(".signin-error").textContent');
   assert(!authenticated);
   await ev('document.querySelector("#signin-factor").value="123456"');
   await click('document.querySelector(".signin-form button[type=submit]")');await wait('document.body.classList.contains("auth-workspace")');
  });
  if(!authenticated)continue;
  if(width<=390)await record('mobile navigation/'+width+'/'+theme,async()=>{
   await click('document.querySelector("#menu")');await wait('document.querySelector("#sidebar").classList.contains("open")');
   await shot('navigation',width,theme);await key('Escape','Escape');
   assert(await ev('!document.querySelector("#sidebar").classList.contains("open")'));
  });
  const selectedRoutes=routes.filter(r=>!process.env.CONSOLE_AUDIT_ROUTES||process.env.CONSOLE_AUDIT_ROUTES.split(',').includes(r));
  for(const [routeIndex,route] of selectedRoutes.entries()){
   // Release page-specific observers and polling between batches.
   if(routeIndex>0&&routeIndex%6===0){
    await send('Page.navigate',{url:'about:blank'});await send('Page.navigate',{url:base+'#'+route});
    await wait('document.body.classList.contains("auth-workspace")');
    await ev('document.querySelector("#theme").value='+JSON.stringify(theme)+';document.querySelector("#theme").dispatchEvent(new Event("change"))');
   }
   await record(route+'/'+width+'/'+theme,async()=>{
   await ev('location.hash='+JSON.stringify(route));
   await wait('!!document.querySelector('+JSON.stringify('#sidebar a[aria-current=page][href="#'+route+'"]')+')');
   await new Promise(r=>setTimeout(r,110));
   await checkLayout(width,route);
   const unnamed=await ev(`[...document.querySelectorAll('main button,main a[href],main input,main select,main textarea,main summary')]
    .filter(n=>n.checkVisibility()&&!n.matches('input[type=hidden]'))
    .filter(n=>!n.getAttribute('aria-label')&&!n.getAttribute('aria-labelledby')&&!n.title&&
     !(n.labels?.length)&&(n.matches('input,select,textarea')||!n.textContent.trim()))
    .map(n=>n.tagName.toLowerCase()+'.'+n.className).slice(0,20)`);
   if(unnamed.length)accessibilityFindings.push({route,width,theme,unnamed});
   if(process.env.CONSOLE_ACTION_INVENTORY){
    const controls=await ev(`[...document.querySelectorAll('main button,main a[href],main summary,main input,main select,main textarea')]
     .filter(n=>n.checkVisibility()&&n.getClientRects().length)
     .map(n=>({type:n.tagName.toLowerCase(),label:(n.getAttribute('aria-label')||n.title||n.labels?.[0]?.textContent||n.textContent||n.getAttribute('placeholder')||'').trim().slice(0,100),disabled:!!n.disabled,href:n.getAttribute('href')||undefined}))`);
    const menus=await ev(`[...document.querySelectorAll('main details')].filter(d=>!d.open&&d.querySelector(':scope > summary')?.getClientRects().length&&d.querySelector('button,a[href]')).length`);
    const menuActions=[];
    for(let i=0;i<menus;i++){
     const found=await ev(`(()=>{const d=[...document.querySelectorAll('main details')].filter(d=>!d.open&&d.querySelector(':scope > summary')?.getClientRects().length&&d.querySelector('button,a[href]'))[${i}];if(!d)return null;d.querySelector(':scope > summary').click();const items=[...d.querySelectorAll('button,a[href]')].filter(n=>n.getClientRects().length).map(n=>({label:(n.getAttribute('aria-label')||n.title||n.textContent||'').trim().slice(0,100),disabled:!!n.disabled}));d.querySelector(':scope > summary').click();return items})()`);
     if(found?.length)menuActions.push(...found);
    }
    actionInventory.push({route,width,theme,controls,menuActions});
   }
   if(process.env.CONSOLE_AUDIT_SCAN_ONLY)return;
   if(['overview','support','plans','security'].includes(route))await shot(route,width,theme);
   // Exercise safe, non-committing controls, then close their dialogs.
   const candidates=await ev('[...document.querySelectorAll("main button")].filter(b=>!b.disabled&&b.getClientRects().length&&b.checkVisibility()&&/^(add|edit|view|details|preview|open conversation|filters|create)\\b/i.test((b.getAttribute("aria-label")||b.textContent).trim())).slice(0,2).map(b=>({label:(b.getAttribute("aria-label")||b.textContent).trim(),index:[...document.querySelectorAll("main button")].indexOf(b)}))');
   for(const candidate of candidates){
    if(await ev('!!document.querySelector("dialog[open]")'))break;
    await ev('document.querySelectorAll("main button")['+candidate.index+']?.click()');
    await new Promise(r=>setTimeout(r,150));
    if(!await ev('!!document.querySelector("dialog[open]")'))continue;
    await checkLayout(width,route+'/'+candidate.label);
    const hasDraft=await ev('(()=>{const d=[...document.querySelectorAll("dialog[open]")].at(-1),f=[...d.querySelectorAll("textarea,input[type=text],input:not([type])")].find(n=>!n.disabled&&!n.readOnly);if(!f)return false;window.auditDraft=f;f.value="Synthetic draft မြန်မာအမည်";f.dispatchEvent(new Event("input",{bubbles:true}));return true})()');
    await ev('window.dispatchEvent(new Event("focus"))');await new Promise(r=>setTimeout(r,180));
    if(hasDraft)assert(await ev('window.auditDraft.isConnected&&window.auditDraft.value==="Synthetic draft မြန်မာအမည်"'),'draft lost '+route);
    await key('Tab','Tab');assert(await ev('(()=>{const d=[...document.querySelectorAll("dialog[open]")].at(-1);return !!d&&(document.activeElement===document.body||d.contains(document.activeElement))})()'),'focus escaped modal '+route);
    for(let i=0;i<4&&await ev('!!document.querySelector("dialog[open]")');i++){await key('Escape','Escape');await new Promise(r=>setTimeout(r,50))}
    assert(!await ev('!!document.querySelector("dialog[open]")'),'dialog failed to close '+route);
   }
   });
  }
  if(process.env.CONSOLE_AUDIT_SCAN_ONLY)continue;
  await record('appearance/'+width+'/'+theme,async()=>{
   await ev('document.querySelector("#profile").open=true;document.querySelector("#appearance-open").click()');await wait('!!document.querySelector("#appearance[open]")');
   await checkLayout(width,'appearance');assert(await ev('document.querySelectorAll("#appearance .appearance-group").length===4'));
   await shot('appearance',width,theme);await key('Escape','Escape');
  });
  await record('logout/'+width+'/'+theme,async()=>{
   await ev('document.querySelector("#profile").open=true;document.querySelector("#signout").click()');await wait('!!document.querySelector(".signin-form")');
   assert(!authenticated);assert(await ev('getComputedStyle(document.querySelector("header")).display==="none"'));
   factorRequired=false;
   await ev('document.querySelector("#signin-username").value="fixture";document.querySelector("#signin-password").value="fixture-password";document.querySelector(".signin-form").requestSubmit()');
   await wait('document.body.classList.contains("auth-workspace")');
  });
  await record('admin permissions/'+width+'/'+theme,async()=>{
   authenticated=true;limited=true;await send('Page.navigate',{url:'about:blank'});await send('Page.navigate',{url:base+'#admins'});
   await wait('document.querySelector("#crumb").textContent==="Access denied" && document.querySelector("main").textContent.includes("Unavailable")');
   assert(await ev('!document.querySelector("#sidebar a[href=\\"#admins\\"]")'));
  });
  await record('unavailable state/'+width+'/'+theme,async()=>{
   limited=false;unavailable=true;await send('Page.navigate',{url:'about:blank'});await send('Page.navigate',{url:base+'#support'});
   await wait('!!document.querySelector("main h1")');await wait('document.querySelector("main").textContent.includes("Unable to load this workspace")');await checkLayout(width,'unavailable');unavailable=false;
  });
 }
}finally{
 await writeFile(join(output,(process.env.CONSOLE_AUDIT_SCAN_ONLY?'audit-scan--':'audit-results--')+(process.env.CONSOLE_AUDIT_WIDTHS||'all').replaceAll(',','-')+'.json'),JSON.stringify({results,failures,accessibilityFindings,actionInventory,syntheticWrites:writes.length},null,2));
 ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}
console.log('Audit passed',results.length,'failed',failures.length,'synthetic writes',writes.length);
if(failures.length)process.exitCode=1;


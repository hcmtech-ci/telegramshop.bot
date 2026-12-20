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
const server=createServer(async(req,res)=>{
 const p=new URL(req.url,'http://localhost').pathname;res.setHeader('Cache-Control','no-store');
 if(p.startsWith('/api/')){res.setHeader('Content-Type','application/json');return res.end(JSON.stringify(fixtures[p]??{items:[],total:0,limit:25,offset:0}))}
 if(/^\/console\/flags\/[a-z]{2}\.svg$/.test(p)){try{res.setHeader('Content-Type','image/svg+xml');return res.end(await readFile(new URL('./console-ui/'+p.replace('/console/',''),import.meta.url)))}catch{res.writeHead(404);return res.end()}}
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

 const clickText=async text=>{const expr='[...document.querySelectorAll("button,summary")].find(n=>n.textContent.trim()==='+JSON.stringify(text)+'&&n.getClientRects().length)';await wait('!!('+expr+')');await evaluate('('+expr+').click()')};
 const navigate=async route=>{await send('Page.navigate',{url:'about:blank'});await send('Page.navigate',{url:base+'#'+route});await wait('!!document.querySelector("main h1") && location.hash==='+JSON.stringify('#'+route));};
 const capture=async(name,width,theme)=>{
  const layout=await evaluate("(()=>{const d=document.querySelector('dialog[open]'),p=[...document.querySelectorAll('details[open] > .profile-menu,details[open] > .freshness-popover,details[open] > .management-overflow-items')].find(n=>n.getClientRects().length),r=(d||p)?.getBoundingClientRect();return {scroll:document.documentElement.scrollWidth,rect:r?{left:r.left,right:r.right,top:r.top,bottom:r.bottom}:null}})()");
  assert(layout.scroll<=width+1,'page overflow '+name);if(layout.rect)assert(layout.rect.left>=-1&&layout.rect.right<=width+1&&layout.rect.top>=-1&&layout.rect.bottom<=901,'overlay bounds '+name);
   if(!process.env.CONSOLE_FINAL_AUDIT){const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,name+'--'+width+'--'+theme+'.png'),Buffer.from(shot.data,'base64'))}
 };
 for(const width of (process.env.CONSOLE_AUDIT_WIDTH?[Number(process.env.CONSOLE_AUDIT_WIDTH)]:[360,768,1440]))for(const theme of (process.env.CONSOLE_AUDIT_THEME?[process.env.CONSOLE_AUDIT_THEME]:['light','dark'])){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<=390});
  await navigate('overview');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await evaluate('document.querySelector("#profile summary").click()');await wait('document.querySelector("#profile").open');
  await capture('profile-menu',width,theme);
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape'});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape'});
  assert(await evaluate('!document.querySelector("#profile").open && document.activeElement===document.querySelector("#profile summary")'),'profile escape');
  await wait('!!document.querySelector(".freshness-info summary")');
  await evaluate('document.querySelector(".freshness-info summary").click()');await wait('document.querySelector(".freshness-info").open');await capture('freshness-popover',width,theme);
  await navigate('wallet');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await wait('document.querySelectorAll(".shop-record-card .compact-record-title").length===2');
  await evaluate('document.querySelectorAll(".shop-record-card .compact-record-title")[0].click()');
  await wait('!!document.querySelector(".wallet-detail-dialog[open]")');await capture('wallet-details',width,theme);
  assert(await evaluate('document.querySelectorAll(".wallet-detail-tile").length===3 && !!document.querySelector(".wallet-detail-footer button")'),'wallet summary missing');
  await clickText('Adjust wallet');await wait('!!document.querySelector("dialog[open] input[name=delta_mmk]")');
  await evaluate('[...document.querySelectorAll("dialog[open]")].at(-1).close()');
  await evaluate('document.querySelector(".wallet-detail-dialog").close()');
  await evaluate('document.querySelectorAll(".shop-record-card .compact-record-title")[1].click()');
  await wait('!!document.querySelector(".wallet-detail-dialog[open]")');await capture('wallet-long-name',width,theme);
  await evaluate('document.querySelector(".wallet-detail-dialog").close()');
  await navigate('templates');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await wait('document.querySelectorAll(".compact-settings-row").length===3');
  for(let i=0;i<3;i++){
   await evaluate('document.querySelectorAll(".compact-settings-row")[ '+i+' ].click()');
   await wait('!!document.querySelector(".template-form textarea")');
   if(i===0){
    await capture('template-edit',width,theme);
    await evaluate('window.templateDraft=document.querySelector(".template-form textarea");window.templateDraft.value="မင်္ဂလာပါ draft {customer_name}";document.querySelector("[aria-label=Refresh]").click()');
    await wait('document.querySelectorAll(".compact-settings-row").length===3');
    assert(await evaluate('document.querySelector(".template-form textarea")===window.templateDraft && window.templateDraft.value.includes("draft")'),'template draft lost');
    await clickText('Preview');await wait('!!document.querySelector(".template-preview-text")');await capture('template-preview',width,theme);
    await evaluate('[...document.querySelectorAll("dialog[open]")].at(-1).querySelector(".template-footer button").click()');
    await clickText('Save');await wait('document.querySelectorAll("dialog.template-dialog[open]").length===2');
    await capture('template-verification',width,theme);
    await evaluate('[...document.querySelectorAll("dialog[open]")].at(-1).close()');
   }
   await evaluate('document.querySelector(".template-dialog[open] .template-footer button").click()');
  }
  await navigate('support');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await wait('!!document.querySelector(".support-inbox-card")');await capture('support-inbox',width,theme);
  await clickText('Open conversation');await wait('!!document.querySelector(".support-reply-form textarea")');
  await capture('support-conversation',width,theme);
  await evaluate('document.querySelector(".support-reply-form textarea").value="Preserved draft"');
  await clickText('Mark read');await wait('!!document.querySelector(".support-inbox-card")');
  assert(await evaluate('document.querySelector(".support-reply-form textarea").value==="Preserved draft"'),'support draft lost on refresh');
  await clickText('Review reply');await wait('[...document.querySelectorAll("dialog[open] h2")].some(n=>n.textContent==="Confirm support reply")');
  await evaluate('[...document.querySelectorAll("dialog[open]")].reverse().forEach(d=>d.close())');
  await navigate('notifications');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await wait('!!document.querySelector(".ops-card button")');await evaluate('document.querySelector(".ops-card button").click()');
  await wait('!!document.querySelector(".ops-evidence-record")');await capture('notification-delivery',width,theme);
  await clickText('Mark read');
  await wait('document.querySelector(".ops-detail-notes").textContent.includes("Personal read state · Read")');
  assert(await evaluate('document.querySelector(".ops-detail-heading").textContent.includes("pending") && document.querySelector(".ops-evidence-record").textContent.includes("completed")'),'read state changed delivery evidence');
  await navigate('groups');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await wait('!!document.querySelector(".vpn-card-menu summary")');
  await evaluate('document.querySelector(".vpn-card-menu summary").click()');
  await wait('!!document.querySelector(".vpn-card-menu[open]")');await new Promise(r=>setTimeout(r,100));
  await capture('action-menu',width,theme);
  await navigate('settings');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));await wait("!![...document.querySelectorAll('.compact-settings-row')].find(n=>n.querySelector('strong')?.textContent==='Configuration audit')");await evaluate("[...document.querySelectorAll('.compact-settings-row')].find(n=>n.querySelector('strong')?.textContent==='Configuration audit').click()");
  await wait('!!document.querySelector("dialog[open] .admin-audit-table tbody tr")');await capture('configuration-audit',width,theme);
  await navigate('customers');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));await clickText('Synthetic Customer');
  await wait('!!document.querySelector("dialog.vpn-drawer[open]")');await capture('customer-details',width,theme);
  await evaluate("[...document.querySelectorAll('dialog[open]')].reverse().forEach(d=>d.close())");
  await evaluate("import('./components.js').then(m=>{m.confirmDialog('Confirm review','Synthetic review preview');return true})");
  await wait('!!document.querySelector("#dialog[open]")');await capture('confirmation',width,theme);
  await evaluate('document.querySelector("#dialog").close("cancel")');
  await navigate('operations');await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  if(await evaluate('!!document.querySelector(".compact-tabs-more summary")?.getClientRects().length'))await evaluate('document.querySelector(".compact-tabs-more summary").click()');
  await clickText('Audit History');await wait('!!document.querySelector(".admin-audit-table tbody tr")');await capture('operational-audit',width,theme);
 }
 console.log('Overlay checks passed: 15 views × 3 widths × 2 themes; keyboard dismissal and focus restored.');
}finally{ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200})}

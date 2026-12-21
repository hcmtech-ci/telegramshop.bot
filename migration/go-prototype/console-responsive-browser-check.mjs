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
fixtures['/api/console/build']={version:'v1.0.0_hcm',go:'go1.26',schema:29,sqlite:'3',os:'linux',arch:'amd64',installation:'systemd',admin_web:'embedded',mini_app:'embedded'};
fixtures['/api/console/releases']={current:'v1.0.0_hcm',latest:'v1.0.1_hcm',state:'available',checked:1797680000,notify_owner:true};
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
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id,t=setTimeout(()=>{pending.delete(n);reject(Error('CDP timeout '+method))},20000);pending.set(n,{resolve:r=>{clearTimeout(t);resolve(r)},reject:e=>{clearTimeout(t);reject(e)}});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value};
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timeout '+expression)};
 await send('Page.enable');await send('Runtime.enable');
 const base='http://127.0.0.1:'+server.address().port+'/console/';

 const clickText=async text=>{const expr='[...document.querySelectorAll("button,summary")].find(n=>n.textContent.trim()==='+JSON.stringify(text)+'&&n.getClientRects().length)';await wait('!!('+expr+')');await evaluate('('+expr+').click()')};
 const navigate=async route=>{
  if(!await evaluate('location.href.startsWith('+JSON.stringify(base)+')'))await send('Page.navigate',{url:base+'#'+route});
  else await evaluate('location.hash='+JSON.stringify(route));
  await wait('!!document.querySelector('+JSON.stringify('#sidebar a[aria-current=page][href="#'+route+'"]')+') && !!document.querySelector("main h1")');
 };
 const capture=async(name,width,theme)=>{
  const layout=await evaluate("(()=>{const d=document.querySelector('dialog[open]'),p=[...document.querySelectorAll('details[open] > .profile-menu,details[open] > .freshness-popover,details[open] > .management-overflow-items')].find(n=>n.getClientRects().length),r=(d||p)?.getBoundingClientRect();return {scroll:document.documentElement.scrollWidth,rect:r?{left:r.left,right:r.right,top:r.top,bottom:r.bottom}:null}})()");
  assert(layout.scroll<=width+1,'page overflow '+name);if(layout.rect)assert(layout.rect.left>=-1&&layout.rect.right<=width+1&&layout.rect.top>=-1&&layout.rect.bottom<=901,'overlay bounds '+name);
  const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,name+'--'+width+'--'+theme+'.png'),Buffer.from(shot.data,'base64'));
 };
 const routes=['overview','groups','panels','inbounds','clients','customers','plans','orders','renewals','redeem','wallet','topups','transactions','accounts','health','sync','transfers','operations','allocation','notifications','telegram','support','templates','backup','admins','security','profile','features','settings'];
 let checks=0;
 for(const width of (process.env.CONSOLE_WIDTHS?process.env.CONSOLE_WIDTHS.split(",").map(Number):[360,768,1440]))for(const theme of ['light','dark']){
  console.log('Checking viewport',width,theme);
  await send('Page.navigate',{url:'about:blank'});
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<=540});
  for(const route of routes.filter(r=>!process.env.CONSOLE_ROUTES||process.env.CONSOLE_ROUTES.split(',').includes(r))){
   if(process.env.CONSOLE_AUDIT&&width===1440&&theme==='dark')console.log('Checking page',route);
   await navigate(route);await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
   await new Promise(r=>setTimeout(r,250));
   const layout=await evaluate('({width:document.documentElement.scrollWidth,viewport:innerWidth,heading:document.querySelector("main h1")?.textContent,legacy:[...document.querySelectorAll("main input,main select,main textarea,dialog[open] input,dialog[open] select,dialog[open] textarea")].filter(n=>n.getClientRects().length&&!n.matches("[type=hidden],[type=checkbox],[type=radio],[type=range],[type=file],[type=button],[type=submit],[type=reset],[type=color]")&&!n.dataset.floatingReady&&!n.closest(".signin-field,.image-picker,.country-picker")).map(n=>[n.tagName,n.type,n.name,n.placeholder,n.getAttribute("aria-label")].join(" "))})');
   if(layout.legacy.length)console.log('Specialized or unstyled fields',route,JSON.stringify(layout.legacy));
   if(process.env.CONSOLE_SUPPORT_DEBUG&&route==='support')console.log('Support layout',await evaluate('JSON.stringify([...document.querySelectorAll(".support-inbox-card,.support-inbox-heading,.support-inbox-card>button")].map(n=>{const s=getComputedStyle(n),r=n.getBoundingClientRect();return [n.className,s.display,s.gridTemplateColumns,s.justifyContent,r.x,r.width,r.y,r.height]}))'));
   if(route==='support'){
    const row=await evaluate('(()=>{const c=document.querySelector(".support-inbox-card"),h=c?.querySelector(".support-inbox-heading"),a=c?.querySelector(".support-inbox-actions"),b=a?.querySelector("button"),u=a?.querySelector(".hc-status");if(!c||!h||!b||!u)return null;const rect=n=>{const r=n.getBoundingClientRect();return {x:r.x,y:r.y,width:r.width,height:r.height,right:r.right,bottom:r.bottom}};return {c:rect(c),h:rect(h),b:rect(b),u:rect(u)}})()');
    assert(row,'support fixture missing');
    if(width>639)assert(row.h.right<=row.u.x+1&&row.u.right<=row.b.x+1&&Math.abs(row.h.y+row.h.height/2-row.b.y-row.b.height/2)<=2&&row.c.height>=76&&row.c.height<=88,'support desktop alignment '+width+JSON.stringify(row));
    else assert(row.b.y>=row.h.bottom&&row.b.width>=row.c.width-24,'support mobile alignment '+JSON.stringify(row));
   }
   assert(layout.width<=width+1,'page overflow '+route+' '+width+' '+theme+' '+JSON.stringify(layout));
   const actionCheck=await evaluate(`(()=>{const buttons=[...document.querySelectorAll('button')].filter(b=>b.getClientRects().length&&!b.closest('#sidebar'));return {total:buttons.length,recognized:buttons.filter(b=>b.dataset.actionTone).length,invalid:buttons.filter(b=>b.dataset.actionTone&&!['teal','green','blue','amber','red','purple','gray'].includes(b.dataset.actionTone)).length}})()`);
   assert.equal(actionCheck.invalid,0,'invalid action tone '+route);
   if(width===1440&&theme==='light'&&process.env.CONSOLE_AUDIT)console.log('Action coverage',route,actionCheck);
   if(!process.env.CONSOLE_AUDIT){
    const shot=await send('Page.captureScreenshot',{format:'png'});
    await writeFile(join(output,route+'--'+width+'--'+theme+'.png'),Buffer.from(shot.data,'base64'));
   }
   if(process.env.CONSOLE_LAYOUT_DIAGNOSTICS){
    const issues=await evaluate(`(()=>{
     const visible=n=>{if(n.closest("details:not([open])")&&!n.closest("summary"))return false;if(!n.checkVisibility({checkVisibilityCSS:true,contentVisibilityAuto:true}))return false;const r=n.getBoundingClientRect(),s=getComputedStyle(n);return r.width>0&&r.height>0&&r.right>0&&r.left<innerWidth&&r.bottom>0&&r.top<innerHeight&&s.visibility!=='hidden'&&s.display!=='none'};
     const box=n=>{const r=n.getBoundingClientRect();return {l:r.left,r:r.right,t:r.top,b:r.bottom}};
     const result=[], nodes=[...document.querySelectorAll('header button,header a,header summary,main button,main a[role=button],main summary,dialog[open] button')].filter(visible);
     for(const n of nodes){
      const label=(n.getAttribute('aria-label')||n.textContent||'').trim().slice(0,50),r=box(n);
      if(n.clientWidth&&n.scrollWidth>n.clientWidth+2&&getComputedStyle(n).overflow!=='hidden')result.push(['button overflow',label]);
      for(const m of nodes){if(m===n||n.contains(m)||m.contains(n)||nodes.indexOf(m)<=nodes.indexOf(n))continue;const q=box(m);
       if(Math.min(r.r,q.r)-Math.max(r.l,q.l)>3&&Math.min(r.b,q.b)-Math.max(r.t,q.t)>3)result.push(['overlap',label,(m.getAttribute('aria-label')||m.textContent||'').trim().slice(0,50)]);
      }
     }
     const brand=document.querySelector('header .app-brand strong');if(brand&&visible(brand)){const r=box(brand),p=box(brand.parentElement);if(r.r>p.r+2||r.l<p.l-2)result.push(['brand clipped'])}
     return result;
    })()`);
    if(issues.length)console.log('LAYOUT ISSUES',route,width,theme,JSON.stringify(issues));
   }
   checks++;
  }
 }
 console.log('Responsive route checks passed: '+checks+' ('+routes.length+' pages × requested widths × 2 themes).');
}finally{ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200})}

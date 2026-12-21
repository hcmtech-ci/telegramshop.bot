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
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id,t=setTimeout(()=>{pending.delete(n);reject(Error('CDP timeout '+method))},20000);pending.set(n,{resolve:r=>{clearTimeout(t);resolve(r)},reject:e=>{clearTimeout(t);reject(e)}});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value};
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timeout '+expression)};
 await send('Page.enable');await send('Runtime.enable');
 const base='http://127.0.0.1:'+server.address().port+'/console/';
 const scenarios=[
  ['transfers',['Preview transfer'],'transfer-preview'],
  ['clients',['@Issue key','!verify'],'client-issue-key'],
  ['groups',['Edit'],'edit-group'],
  ['panels',['Manage','Configuration','Edit configuration'],'edit-panel'],
  ['panels',['Manage','Allocation','Capacity & warnings'],'capacity-limit'],
  ['panels',['Manage','Allocation','Warning settings'],'capacity-warning'],
  ['panels',['Manage','Allocation','Priority'],'allocation-priority'],
  ['panels',['Manage','Allocation','Allocation mode'],'allocation-mode'],
  ['plans',['Standard','Edit plan'],'edit-plan'],
  ['plans',['Standard','Delete plan'],'delete-plan'],
  ['accounts',['Synthetic KBZPay','Edit account'],'edit-payment-account'],
  ['accounts',['Synthetic KBZPay','Delete account'],'delete-payment-account'],  ['panels',['@Add panel'],'add-panel'],
  ['groups',['@Add group'],'add-group'],
  ['plans',['@Add plan'],'add-plan'],
  ['accounts',['@Add account'],'add-payment-account'],
  ['telegram',['~Telegram Bot'],'telegram-settings'],
  ['profile',['~Edit profile'],'edit-profile'],
  ['profile',['~Change password'],'change-password'],
  ['settings',['~General settings'],'general-settings'],
  ['security',['~Enable TOTP'],'enable-totp'],
  ['templates',['~welcome'],'edit-template'],
  ['admins',['Create admin'],'create-admin'],
  ['admins',['Edit'],'edit-admin'],
  ['admins',['Permissions'],'admin-permissions'],
  ['admins',['Telegram link'],'telegram-link'],
  ['wallet',['Synthetic Customer','Adjust wallet'],'wallet-adjustment'],
  ['customers',['Synthetic Customer','Adjust wallet'],'customer-wallet-adjustment'],
  ['customers',['Synthetic Customer','Keys','Free renewal'],'free-renewal'],
  ['topups',['Synthetic Customer','Approve'],'approve-topup'],
  ['topups',['Synthetic Customer','Reject'],'reject-topup'],
 ];
 const clickExpr=label=>label.startsWith('@')
  ? 'document.querySelector('+JSON.stringify('[aria-label="'+label.slice(1)+'"]')+')'
  : label.startsWith('~')
   ? '[...document.querySelectorAll(".compact-settings-row")].find(b=>b.querySelector("strong")?.textContent==='+JSON.stringify(label.slice(1))+')'
   : '[...document.querySelectorAll("button,summary")].find(b=>b.textContent.trim()==='+JSON.stringify(label)+')';
 for(const width of (process.env.CONSOLE_AUDIT_WIDTH?[Number(process.env.CONSOLE_AUDIT_WIDTH)]:process.env.CONSOLE_FINAL_AUDIT?[360,390,768,1024,1440,1920]:process.env.CONSOLE_SHORT?[360]:[360,768,1440]))for(const theme of (process.env.CONSOLE_AUDIT_THEME?[process.env.CONSOLE_AUDIT_THEME]:['light','dark'])){
  await send('Emulation.setDeviceMetricsOverride',{width,height:process.env.CONSOLE_SHORT?600:900,deviceScaleFactor:1,mobile:width===360});
  for(const [route,steps,name] of scenarios){
   if(process.env.CONSOLE_FINAL_AUDIT)console.log('Form',width,theme,name);
   await send('Page.navigate',{url:'about:blank'});
   await send('Page.navigate',{url:base+'#'+route});
   await wait('!!document.querySelector("main h1") && location.hash==='+JSON.stringify('#'+route));
   await evaluate("document.documentElement.dataset.theme="+JSON.stringify(theme));
   for(const step of steps){
    if(step==='!verify'){
     await wait('!!document.querySelector("dialog[open] input[type=password]")');
     await evaluate("(()=>{const p=document.querySelector('dialog[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
     await wait('!!document.querySelector("dialog[open] input[name=user_id]")');
     continue;
    }

    const expression=clickExpr(step);await wait('!!('+expression+')');
    await evaluate('('+expression+').click()');
   }
   await wait('!!document.querySelector("dialog.vpn-drawer:has(form.vpn-form,form.free-renewal-form,form.template-form)[open]")');
   const layout=await evaluate("(()=>{const d=document.querySelector('dialog.vpn-drawer:has(form)[open]'),r=d.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,scroll:document.documentElement.scrollWidth}})()");
   assert(layout.left>=0&&layout.right<=width+1&&layout.top>=0&&layout.bottom<=901&&layout.scroll<=width,'overflow '+name+' '+width);
   const actions=await evaluate("(()=>{const d=document.querySelector('dialog.vpn-drawer:has(form)[open]');const b=d.querySelector('form button[type=submit]');if(!b)return null;const r=b.getBoundingClientRect(),q=d.getBoundingClientRect();return {top:r.top,bottom:r.bottom,dialogTop:q.top,dialogBottom:q.bottom}})()");
   if(width===360&&actions)assert(actions.top>=actions.dialogTop&&actions.bottom<=actions.dialogBottom+1,'footer clipped '+name);
   if(process.env.CONSOLE_SHORT){
    const fit=await evaluate("(()=>{const d=document.querySelector('dialog.vpn-drawer:has(form)[open]'),c=d.querySelector('.vpn-drawer-content'),b=d.querySelector('form button[type=submit]');if(!c||!b)return true;c.scrollTop=c.scrollHeight;const r=b.getBoundingClientRect(),q=d.getBoundingClientRect();const ok=r.top>=q.top&&r.bottom<=q.bottom+1;c.scrollTop=0;return ok})()");
    assert(fit,'scrolled footer clipped '+name);
   }   const polish=await evaluate("(()=>{const d=document.querySelector('dialog.vpn-drawer:has(form)[open]'),f=d.querySelector('.admin-form-actions');if(!f)return true;const c=d.querySelector('.vpn-drawer-content');if(c)c.scrollTop=c.scrollHeight;const b=f.getBoundingClientRect(),q=d.getBoundingClientRect(),fields=[...f.closest('form').querySelectorAll('input:not([type=hidden]),select,textarea')].filter(n=>n.getClientRects().length);const last=fields.at(-1)?.getBoundingClientRect();const ok=b.top>=q.top&&b.bottom<=q.bottom+1&&(!last||last.bottom<=b.top+1)&&f.querySelector('button[type=button]')&&f.querySelector('button[type=submit]');if(c)c.scrollTop=0;return !!ok})()");
   assert(polish,'action row or last field obscured '+name+' '+width);
   if(!process.env.CONSOLE_FINAL_AUDIT){const shot=await send('Page.captureScreenshot',{format:'png'});
    await writeFile(join(output,name+'--'+width+'--'+theme+'.png'),Buffer.from(shot.data,'base64'))}
   await evaluate("window.dispatchEvent(new Event('focus'))");
   await new Promise(r=>setTimeout(r,120));
   assert(await evaluate('!!document.querySelector("dialog.vpn-drawer:has(form)[open]")'),'focus refresh closed '+name);
   await evaluate("[...document.querySelectorAll('dialog[open]')].reverse().forEach(d=>d.close('cancel'))");
  }
 }
 console.log('Centered form checks passed: '+scenarios.length+' forms at '+(process.env.CONSOLE_FINAL_AUDIT?6:process.env.CONSOLE_SHORT?1:3)+' widths and 2 themes.');
}finally{ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200})}

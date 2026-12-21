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
let cleanupState="none",cleanupRevision=0;
let revoked=false,lastSearch=null,stopState=null,workflowCalls=[],consentRevoked=false;
const samples={
 keys:{id:11,kind:'o',plan:'Standard',status:'completed'},
 customers:{id:41,name:'U Kyaw',username:'kyaw',balance_mmk:'12000',key_count:2,status:'active'},
 plans:{id:1,group_id:1,group_name:'Singapore',code:'standard',name:'Standard',quota_gb:'20',validity_days:30,price_mmk:'3000',device_limit:2,active:1},
 orders:{id:4,customer_name:'U Kyaw',group_name:'Singapore',plan:'Standard',amount_mmk:'3000',status:'completed',created:'2026-12-18'},
 renewals:{id:2,customer_name:'U Kyaw',plan:'Standard',amount_mmk:'3000',duration_days:30,status:'pending',created_at:'2026-12-18'},
 redeem:{id:'FREE-SYNTHETIC',group_name:'Singapore',plan:'SG',duration_days:30,use_count:0,usage_limit:1,active:1,can_delete:1,expires_at:'',created:'2026-12-18'},
 wallet:{id:41,name:'U Kyaw',balance_mmk:'12000'},
 transactions:{id:3,customer_name:'U Kyaw',delta_mmk:'12000',reason:'Top-up',created:'2026-12-18'},
 topups:{id:5,customer_name:'U Kyaw',amount_mmk:'5000',status:'pending',created:'2026-12-18',has_proof:0},
 accounts:{id:1,name:'Fixture account',account_number:'TEST ONLY',instructions:'Synthetic instructions',active:1}
};
const server=createServer(async(req,res)=>{
 const url=new URL(req.url,'http://localhost'),path=url.pathname;
 if(path.startsWith('/api/')){
  res.setHeader('Content-Type','application/json');
  if(path==='/api/console/session')return res.end(JSON.stringify({role:revoked?'admin':'owner',csrf:'synthetic',permissions:Object.fromEntries(['panels','keys','customers','monitoring','owner','plans','renewals','wallet','payments','security'].map(p=>[p,!revoked]))}));
  if(revoked){res.writeHead(403);return res.end('{}')}
  if(path==='/api/health/global')return res.end(JSON.stringify({GlobalStop:stopState}));
  if(path==='/api/key-retention/preview/order/4')return res.end(JSON.stringify({key_id:4,panel_id:1,inbound_id:2,review_state:cleanupState,review_revision:cleanupRevision,connectivity:'reachable',identity_verified:true,retention_elapsed:true,pending_renewal:false,confirmed_expiry_ms:1700000000000,blocking_reasons:[]}));
  if(req.method==='POST'){
   workflowCalls.push(path);
   if(path==='/api/key-retention/review/order/4'){
    let body='';for await(const chunk of req)body+=chunk;
    const form=new URLSearchParams(body);
    assert.equal(form.get('expected_state'),cleanupState);
    assert.equal(form.get('expected_revision'),String(cleanupRevision));
    assert.equal(form.get('confirm'),'true');
    cleanupState=form.get('state');cleanupRevision++;res.writeHead(204);return res.end();
   }
   if(/^\/api\/console\/keys\/o\/11\/automation\/synthetic-mandate-0001\/revoke$/.test(path)){consentRevoked=true;res.writeHead(204);return res.end()}
   if(path==='/api/security/reauthenticate')return res.end('{}');
   if(path==='/api/console/redeem-batches')return res.end(JSON.stringify({codes:['FREE-SYNTHETIC1','FREE-SYNTHETIC2']}));
   if(/^\/api\/console\/renewals\/\d+\/preview$/.test(path))return res.end(JSON.stringify({price_mmk:'3000',current_quota_bytes:'10737418240',used_bytes:'1024',remaining_bytes:'10737417216',current_expiry_ms:1900000000000,new_quota_bytes:'21474836480',new_expiry_ms:1902592000000,review_token:'synthetic-review'}));
   if(/^\/api\/console\/renewals\/\d+\/approve$/.test(path)){res.writeHead(204);return res.end()}
  }
  if(path==='/api/console/shop/groups')return res.end(JSON.stringify({items:[{id:1,name:'Singapore',country_code:'SG',status:'active'}]}));
  if(path==='/api/console/keys/o/11/automation')return res.end(JSON.stringify({items:[{id:'synthetic-mandate-0001',state:consentRevoked?'revoked':'active',trigger:'expiry',trigger_value:7,price_mmk:'3000',data_policy:'add',time_policy:'replace',max_per_execution_mmk:'3000',spending_limit_mmk:'6000',max_executions:2,consented_at:'2026-12-18'}]}));
  const resource=path.split('/').at(-1);
  if(path.startsWith('/api/console/shop/') && samples[resource]){lastSearch=url.searchParams.get('search');return res.end(JSON.stringify({items:[samples[resource]],total:1,limit:25,offset:0,credits_mmk:'12000',debits_mmk:'0'}))}
  res.writeHead(404);return res.end('{}');
 }
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^(?:[a-z0-9.-]+|flags\/[a-z]{2}\.svg)$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.svg')?'image/svg+xml':name.endsWith('.jpg')?'image/jpeg':'text/html');
  let data=await readFile(new URL(name,root));if(name==='index.html')data=Buffer.from(data.toString().replace('<body>','<body><div role="note" style="position:fixed;bottom:2px;right:4px;font-size:11px;z-index:9;opacity:.75">Synthetic preview</div>'));res.end(data);
 }catch{res.writeHead(404);res.end()}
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
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression+' dialogs='+JSON.stringify(await evaluate("[...document.querySelectorAll('dialog[open]')].map(d=>d.textContent.slice(0,600))"))+' errors='+JSON.stringify(errors))};
 await send('Runtime.enable');await send('Page.enable');
 if(process.env.CONSOLE_RECORD_AUDIT){
  for(const width of [360,390,768,1024,1440,1920])for(const theme of ['light','dark']){
   await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<=390});
   await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#redeem'});
   await wait("!!document.querySelector('.redeem-card')");
   await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
   for(const page of ['redeem','plans','accounts','wallet','transactions','orders','renewals','topups','customers']){
    await evaluate("location.hash="+JSON.stringify(page));
    await wait("document.querySelector('#sidebar a[aria-current=page]')?.getAttribute('href')==="+JSON.stringify('#'+page)+" && !!document.querySelector('.shop-card')");
    assert(await evaluate("document.documentElement.scrollWidth<=innerWidth+1"),'overflow '+page+' '+width+' '+theme);
    assert(await evaluate("!!document.querySelector('.shop-card .record-tiles,.shop-card .redeem-tiles')"),'tiles '+page);
    assert(await evaluate("(()=>{const g=document.querySelector('.shop-card .record-action-grid');if(!g)return true;const s=getComputedStyle(g),r=g.getBoundingClientRect();return s.display==='grid'&&[...g.children].every(b=>{const q=b.getBoundingClientRect();return q.left>=r.left-1&&q.right<=r.right+1&&q.height>=40})})()"),'action grid bounds '+page);
    if(page==='redeem'){
     assert(await evaluate("!!document.querySelector('.redeem-footer progress')")===false,'progress is outside footer');
     assert(await evaluate("!!document.querySelector('.redeem-card progress[aria-label]') && !!document.querySelector('.redeem-footer button')"),'usage and actions');
    }
    if([360,1440].includes(width)&&['redeem','plans','wallet','transactions'].includes(page)){
     const shot=await send('Page.captureScreenshot',{format:'png'});
     await writeFile(join(output,'record-'+page+'-'+width+'-'+theme+'.png'),Buffer.from(shot.data,'base64'));
    }
   }
  }
  assert.deepEqual(workflowCalls,[]);assert.deepEqual(errors,[]);
  console.log('Record card checks passed: six widths, two themes, nine shop pages.');
 }else if(process.env.CONSOLE_CLEANUP_AUDIT){
 for(const width of [360,768,1440])for(const theme of ['light','dark']){
  cleanupState='none';cleanupRevision=0;
  await send('Page.navigate',{url:'about:blank'});
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width===360});
  await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#orders'});
  await wait("!!document.querySelector('.shop-card')");
  await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
  await evaluate("document.querySelector('.shop-card .compact-record-title').click()");
  await wait("!!document.querySelector('.shop-drawer[open]')");
  await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(b=>b.textContent==='Expired key review').click()");
  await wait("document.querySelectorAll('.shop-drawer[open]').length===2 && [...document.querySelectorAll('.shop-drawer[open] button')].some(b=>b.textContent==='pending review')");
  await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(b=>b.textContent==='pending review').click()");
  await wait("!!document.querySelector('.shop-drawer[open] input[type=password]')");
  await evaluate("(()=>{const p=document.querySelector('.shop-drawer[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
  await wait("[...document.querySelectorAll('.shop-drawer[open] button')].some(b=>b.textContent==='reviewed')");
  assert.equal(cleanupState,'pending_review');
  assert(await evaluate("document.documentElement.scrollWidth<=innerWidth+1"));
  const shot=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(output,'cleanup-review-'+width+'-'+theme+'.png'),Buffer.from(shot.data,'base64'));
  await evaluate("[...document.querySelectorAll('.shop-drawer[open]')].reverse().forEach(d=>d.close())");
 }
 console.log('Cleanup review: six responsive authenticated synthetic workflows passed.');
}else if(process.env.CONSOLE_REDEEM_AUDIT){
  for(const width of [360,768,1440])for(const theme of ['light','dark']){
   await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width===360});
   await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#redeem'});
   await wait("!!document.querySelector('.redeem-card .record-action-grid')");
   await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'));Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.auditCopiedCode=text}}})");
   for(const view of ['Cards','List']){
    await evaluate("document.querySelector('[aria-label=\""+view+" view\"]').click()");
    if(view==='Cards'){
     await wait("!!document.querySelector('.redeem-card .record-action-grid')");
     assert(await evaluate("[...document.querySelectorAll('.redeem-card .record-action-grid button')].map(b=>b.getAttribute('aria-label')||b.textContent).join('|')==='View details|Copy code|Edit|Disable|Redemption history|Delete'"),'complete card actions');
     await evaluate("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.auditCopiedCode=text}}});[...document.querySelectorAll('.redeem-card .record-action-grid button')].find(b=>b.getAttribute('aria-label')==='Copy code').click()");
     await wait("window.auditCopiedCode==='FREE-SYNTHETIC'");
     await evaluate("[...document.querySelectorAll('.redeem-card .record-action-grid button')].find(b=>b.getAttribute('aria-label')==='View details').click()");
     await wait("!!document.querySelector('.shop-drawer[open]')");
     await evaluate("document.querySelector('.shop-drawer[open] > button').click()");
     await evaluate("[...document.querySelectorAll('.redeem-card .record-action-grid button')].find(b=>(b.getAttribute('aria-label')||b.textContent)==='Edit').click()");
     await wait("!!document.querySelector('.shop-drawer[open] input[name=expires_at]')");
     await evaluate("document.querySelector('.shop-drawer[open] > button').click()");
     continue;
    }
    const menu=view==='Cards'?'.shop-card-menu':'.vpn-table .management-overflow';
    await wait("!!document.querySelector("+JSON.stringify(menu+" summary")+")");
    await evaluate("document.querySelector("+JSON.stringify(menu+" summary")+").click()");
    await wait("!!document.querySelector("+JSON.stringify(menu+"[open]")+")");
    assert(await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].map(b=>b.textContent.trim()).join('|')==='View details|Copy code|Edit|Disable|Redemption history|Delete'"),'complete redeem menu');
    assert(await evaluate("!!document.querySelector("+JSON.stringify(menu+" .management-danger svg[data-icon=trash]")+")"),'delete trash icon');
    const alignment=await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" .management-overflow-items button")+ ")].map(b=>{const i=b.querySelector('svg'),s=b.querySelector('.management-action-label');return [b.textContent,i?.getBoundingClientRect().right,s?.getBoundingClientRect().left,getComputedStyle(b).justifyContent]})");
    assert(alignment.length===6&&alignment.every(([,right,left,justify])=>right<=left&&['flex-start','flow-start','start'].includes(justify)),'left-aligned menu icons and labels '+JSON.stringify(alignment));
    assert(await evaluate("!!document.querySelector("+JSON.stringify(menu+" svg[data-icon=eye]")+") && !!document.querySelector("+JSON.stringify(menu+" svg[data-icon=history]")+")"),'details and history icons');
    if([360,1440].includes(width)){
     const shot=await send('Page.captureScreenshot',{format:'png'});
     await writeFile(join(output,'redeem-actions-'+view+'-'+width+'-'+theme+'.png'),Buffer.from(shot.data,'base64'));
    }
    await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].find(b=>b.textContent==='Copy code').click()");
    await wait("window.auditCopiedCode==='FREE-SYNTHETIC'");
    await evaluate("document.querySelector("+JSON.stringify(menu+" summary")+").click()");
    await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].find(b=>b.textContent==='View details').click()");
    await wait("!!document.querySelector('.shop-drawer[open]')");
    assert(await evaluate("document.querySelector('.shop-drawer[open]').textContent.includes('Code expiry') && document.querySelector('.shop-drawer[open]').textContent.includes('No expiry')"),'redeem details');
    assert(await evaluate("document.documentElement.scrollWidth<=innerWidth+1 && document.querySelector('.shop-drawer[open]').scrollWidth<=document.querySelector('.shop-drawer[open]').clientWidth+1"),'redeem overflow');
    await evaluate("document.querySelector('.shop-drawer[open]').close()");
    await evaluate("document.querySelector("+JSON.stringify(menu+" summary")+").click();[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].find(b=>b.textContent==='Edit').click()");
    await wait("!!document.querySelector('.shop-drawer[open] input[name=expires_at]')");
    await evaluate("document.querySelector('.shop-drawer[open]').close()");
    await evaluate("document.querySelector('[aria-label=\"Cards view\"]').click()");
    await wait("!!document.querySelector('.redeem-card .record-action-grid')");
   }
  }
  for(const page of ['plans','accounts']){
   await evaluate("location.hash="+JSON.stringify(page));
   await wait("document.querySelector('main h1')?.textContent==="+JSON.stringify(page==='plans'?'Plans':'Payment Accounts')+" && !!document.querySelector('.shop-card .record-action-grid')");
   for(const view of ['Cards','List']){
    await evaluate("document.querySelector('[aria-label=\""+view+" view\"]').click()");
    if(view==='Cards'){
     await wait("!!document.querySelector('.shop-card .record-action-grid')");
     assert(await evaluate("[...document.querySelectorAll('.shop-card .record-action-grid button')].map(b=>b.getAttribute('aria-label')||b.textContent).join('|')==='View details|Edit|Delete'"),page+' card actions');
     continue;
    }
    const menu=view==='Cards'?'.shop-card-menu':'.vpn-table .management-overflow';
    await wait("!!document.querySelector("+JSON.stringify(menu+" summary")+")");
    assert(await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].map(b=>b.textContent.trim()).join('|')==='View details|Edit|Delete'"),page+' actions '+view);
   }
  }
  assert.deepEqual(workflowCalls,[]);assert.deepEqual(errors,[]);
  console.log('Redeem action checks passed: 3 widths, 2 themes, Cards/List, copy and details, no mutation requests.');
 }else{
 for(const width of [360,768,1024,1440,1920]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#customers'});
  await wait("!!document.querySelector('.shop-card')");
  for(const page of Object.keys(samples).filter(p=>p!=='keys')){
   await evaluate("location.hash="+JSON.stringify('#'+page));
   await wait("document.querySelector('main h1')?.textContent==="+JSON.stringify({customers:'Customers',plans:'Plans',orders:'Orders',renewals:'Renewals',redeem:'Free Keys & Redeem Codes',wallet:'Wallet',transactions:'Transactions',topups:'Top-ups',accounts:'Payment Accounts'}[page])+" && !!document.querySelector('.shop-card')");
   if(['orders','renewals','topups','transactions','wallet'].includes(page)){
    assert(await evaluate(`(()=>{const c=document.querySelector('.shop-record-card');return c?.querySelector('.shop-card-title')?.textContent==='U Kyaw'&&c.querySelector('.shop-record-amount')?.textContent.includes('MMK')&&c.querySelector('.hc-card-meta')?.textContent.includes('ID Â·')})()`),'record hierarchy '+page+' '+width);
   }
   if(page==='customers'){
    await evaluate("document.querySelector('#theme').value='light';document.querySelector('#theme').dispatchEvent(new Event('change'))");
    if(width===360){const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'search-360.png'),Buffer.from(shot.data,'base64'))}
    assert(await evaluate("getComputedStyle(document.querySelector('.management-search-form')).display==='none'"),'search collapsed');
    await evaluate("document.querySelector('.management-search-control > button').click()");
    await wait("document.activeElement===document.querySelector('.management-search-form input')");
    assert(await evaluate("document.querySelector('.management-search-form').getBoundingClientRect().left>=0 && document.querySelector('.management-search-form').getBoundingClientRect().right<=innerWidth"),'search bounds');
    await evaluate("(()=>{const f=document.querySelector('.management-search-form');f.querySelector('input').value='Kyaw';f.requestSubmit()})()");
    await wait("!!document.querySelector('.shop-card') && !document.querySelector('.management-search-form input')?.value?.length===false");
    assert.equal(lastSearch,'Kyaw','search submitted');
    await evaluate("document.querySelector('.management-search-control > button').click()");
    await evaluate("document.querySelector('.management-search-form button[aria-label=\"Clear search\"]').click()");
    await wait("!!document.querySelector('.shop-card')");
    assert.equal(lastSearch,'','search cleared');
    assert(await evaluate("!document.querySelector('.shop-body .vpn-pagination')"),'single page pagination hidden');
   }
   for(const theme of ['dark','light']){
    await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
    assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'overflow '+page+' '+width+' '+theme);
    const contrast=await evaluate(`(()=>{const card=document.querySelector('.shop-card'),text=card?.querySelector('.hc-card-meta,.compact-fact');if(!text)return false;
     const c=document.createElement('canvas').getContext('2d'),rgb=v=>{c.clearRect(0,0,1,1);c.fillStyle=v;c.fillRect(0,0,1,1);return [...c.getImageData(0,0,1,1).data]};
     const lum=a=>a.slice(0,3).map(n=>{n/=255;return n<=.04045?n/12.92:((n+.055)/1.055)**2.4}).reduce((t,n,i)=>t+n*[.2126,.7152,.0722][i],0);
     const a=lum(rgb(getComputedStyle(text).color)),b=lum(rgb(getComputedStyle(card).backgroundColor));return (Math.max(a,b)+.05)/(Math.min(a,b)+.05)})()`);
    assert(contrast>=4.5,'metadata contrast '+page+' '+theme+' '+contrast);

   }
   if(page==='plans'){
    for(const theme of ['light','dark']){
     await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
     assert(await evaluate("document.documentElement.scrollWidth<=innerWidth && document.querySelector('header').scrollWidth<=innerWidth"),'header overflow '+width);
     assert(await evaluate("document.querySelector('#stop-status').dataset.state==='unknown'"),'unknown stop is not inactive');
     assert(await evaluate("getComputedStyle(document.querySelector('#stop-status'),'::after').content==='none'"),'no duplicate stop label');
     assert(await evaluate("document.querySelector('header').getBoundingClientRect().height===50"),'compact header height');
     if(width===360)assert(await evaluate("[...document.querySelectorAll('header #menu,header #notice,header #profile summary,.management-title-actions button')].filter(n=>n.getClientRects().length).every(n=>{const r=n.getBoundingClientRect();return r.width>=44&&r.height>=44})"),'mobile touch targets');
     if(page==='transactions'){
    assert(await evaluate(`(()=>{const cards=[...document.querySelectorAll('.shop-metric-summary .shop-summary-card')];if(cards.length!==2)return false;const [a,b]=cards.map(c=>c.getBoundingClientRect());return Math.abs(a.width-b.width)<1&&a.top===b.top&&cards[0].dataset.tone==='success'&&cards[1].dataset.tone==='warning'})()`),'equal ledger cards '+width);
   }
   if([360,1440].includes(width)){
      const shot=await send('Page.captureScreenshot',{format:'png'});
      await writeFile(join(output,'toolbar-'+theme+'-'+width+'.png'),Buffer.from(shot.data,'base64'));
     }
    }
   }
   if([360,1440].includes(width)){
    const shot=await send('Page.captureScreenshot',{format:'png'});
    await writeFile(join(output,'f05-'+page+'-'+width+'.png'),Buffer.from(shot.data,'base64'));
   }
   await evaluate("document.querySelector('.shop-card-title').click()");
   await wait("!!document.querySelector('.shop-drawer[open]')");
   if(page==='customers'&&width===360){
    await evaluate("[...document.querySelectorAll('.shop-drawer[open] summary')].find(x=>x.textContent==='Keys').click()");
    await wait("[...document.querySelectorAll('.shop-drawer[open] button')].some(x=>x.textContent==='Renewal consent')");
    await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(x=>x.textContent==='Renewal consent').click()");
    await wait("[...document.querySelectorAll('.shop-drawer[open] button')].some(x=>x.textContent==='Revoke authorization')");
    await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(x=>x.textContent==='Revoke authorization').click()");
    await wait("document.querySelector('#dialog').open");
    await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
    await wait("!!document.querySelector('.shop-drawer[open] input[type=password]')");
    await evaluate("(()=>{const p=document.querySelector('.shop-drawer[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
    await wait("document.querySelector('.shop-drawer[open]') && [...document.querySelectorAll('.shop-drawer[open] p')].some(x=>x.textContent.startsWith('revoked'))");
    assert(workflowCalls.includes('/api/console/keys/o/11/automation/synthetic-mandate-0001/revoke'),'consent revoked');
    await evaluate("[...document.querySelectorAll('.shop-drawer[open]')].reverse().forEach(d=>d.querySelector(':scope > button').click())");
    continue;
   }
   if(page==='redeem'){
    await evaluate("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.auditCopiedCode=text}}})");
    for(const theme of ['light','dark']){
     await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
     for(const view of ['Cards','List']){
      await evaluate("document.querySelector('[aria-label=\""+view+" view\"]').click()");
      await wait("!!document.querySelector('.management-view-switcher [aria-label=\""+view+" view\"][aria-pressed=true]') && !!document.querySelector('main .management-overflow[aria-label],main .management-overflow summary')");
      const menu=view==='Cards'?'.shop-card-menu':'.vpn-table .management-overflow';
      await wait("!!document.querySelector("+JSON.stringify(menu+" summary")+")");
      await evaluate("document.querySelector("+JSON.stringify(menu+" summary")+").click()");
      await wait("!!document.querySelector("+JSON.stringify(menu+"[open]")+")");
      if([360,1440].includes(width)){
       const shot=await send('Page.captureScreenshot',{format:'png'});
       await writeFile(join(output,'redeem-actions-'+view+'-'+width+'-'+theme+'.png'),Buffer.from(shot.data,'base64'));
      }
      await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].find(b=>b.textContent==='Copy code').click()");
      await wait("window.auditCopiedCode==='FREE-SYNTHETIC'");
      await evaluate("document.querySelector("+JSON.stringify(menu+" summary")+").click()");
      await evaluate("[...document.querySelectorAll("+JSON.stringify(menu+" button")+")].find(b=>b.textContent==='View details').click()");
      await wait("!!document.querySelector('.shop-drawer[open]')");
      assert(await evaluate("document.querySelector('.shop-drawer[open]').textContent.includes('Code expiry') && document.querySelector('.shop-drawer[open]').textContent.includes('No expiry')"),'redeem details');
      await evaluate("document.querySelector('.shop-drawer[open] > button').click()");
     }
     await evaluate("document.querySelector('[aria-label=\"Cards view\"]').click()");
     await wait("!!document.querySelector('.shop-card')");
    }
   }
   if(page==='redeem'&&width===360){
    await evaluate("document.querySelector('.shop-drawer[open] > button').click();document.querySelector('.management-title-actions button[aria-label=\"Create redeem codes\"]').click()");
    await wait("!!document.querySelector('.shop-drawer[open] form')");
    await evaluate("document.querySelector('.shop-drawer[open] form').requestSubmit()");
    await wait("document.querySelector('#dialog').open");
    await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
    await wait("!!document.querySelector('.shop-drawer[open] input[type=password]')");
    await evaluate("(()=>{const p=document.querySelector('.shop-drawer[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
    await wait("!!document.querySelector('.shop-code-list')");
    assert(workflowCalls.includes('/api/console/redeem-batches'),'redeem batch created');
    continue;
   }
   if(page==='renewals'&&[360,1440].includes(width)){
    await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(b=>b.textContent==='Review renewal').click()");
    await wait("!!document.querySelector('.shop-drawer[open] input[type=password]')");
    await evaluate("(()=>{const p=document.querySelector('.shop-drawer[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
    await wait("[...document.querySelectorAll('.shop-drawer[open] button')].some(b=>b.textContent==='Preview terms')");
    await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(b=>b.textContent==='Preview terms').form.requestSubmit()");
    await wait("[...document.querySelectorAll('.shop-drawer[open] button')].some(b=>b.textContent==='Confirm and charge')");
    await evaluate("[...document.querySelectorAll('.shop-drawer[open] button')].find(b=>b.textContent==='Confirm and charge').click()");
    await wait("document.querySelector('#dialog').open");
    await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
    await wait("![...document.querySelectorAll('.shop-drawer[open] button')].some(b=>b.textContent==='Confirm and charge')");
    assert(workflowCalls.some(p=>p.endsWith('/approve')),'renewal confirmed');
    continue;
   }
   await evaluate("document.querySelector('.shop-drawer[open] > button').click()");
  }
 }
 stopState=true;await evaluate("window.dispatchEvent(new Event('focus'))");await wait("document.querySelector('#stop-status')?.dataset.state==='active'");
 await evaluate("document.querySelector('#stop-status').click()");
 await wait("!!document.querySelector('dialog[open][aria-labelledby=stop-detail-title]')");
 assert(await evaluate("document.querySelector('dialog[open][aria-labelledby=stop-detail-title]').textContent.includes('active')"),'stop details');
 await evaluate("document.querySelector('dialog[open][aria-labelledby=stop-detail-title] button').click()");
 stopState=false;await evaluate("window.dispatchEvent(new Event('focus'))");await wait("document.querySelector('#stop-status')?.dataset.state==='inactive'");
 revoked=true;await evaluate("window.dispatchEvent(new Event('focus'))");
 await wait("!document.querySelector('nav a[href=\"#clients\"]')");
 assert.deepEqual(errors,[]);console.log('F05 UI: five widths, themes, details, revoked navigation and overflow passed');
 }
}finally{
 ws?.close();child.kill();server.close();await new Promise(r=>child.exitCode!==null?r():child.once('exit',r));
 await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}

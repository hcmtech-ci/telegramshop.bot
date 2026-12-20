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
let revoked=false,clientEnabled=true,clientMutations=0;
const panel={id:1,name:'Singapore 01',vpn_host:'vpn.example.test',enabled:true};
const inbound={id:13,remark:'VLESS TLS',protocol:'vless',port:443,total_clients:7,online_clients:1};
const cap={panel_id:1,fresh:true,max_panel_clients:85,actual_clients:7,reserved_clients:1,available_clients:77,
 inbounds:[{inbound_id:13,actual_clients:7,reserved_clients:1,max_clients:8,eligible:true}]};
const host={sampled_at:Math.floor(Date.now()/1000),cpu_percent:32,memory:{used:2**30,total:4*2**30},disk:{used:8*2**30,total:32*2**30},uptime_seconds:86400,network:{rx_bytes_per_sec:12000,tx_bytes_per_sec:9000}};
const server=createServer(async(req,res)=>{
 const url=new URL(req.url,'http://localhost'),path=url.pathname;
 if(path.startsWith('/api/')){
  res.setHeader('Content-Type','application/json');
  if(path==='/api/console/session')return res.end(JSON.stringify({role:revoked?'admin':'owner',csrf:'synthetic',permissions:Object.fromEntries(['panels','keys','customers','monitoring','owner'].map(p=>[p,!revoked]))}));
  if(revoked){res.writeHead(403);return res.end('{}')}
  if(req.method==='POST'&&path==='/api/security/reauthenticate')return res.end('{}');
  if(req.method==='POST'&&/^\/api\/panels\/1\/clients\/U-Kyaw\/(enable|disable)$/.test(path)){
   let body='';for await(const part of req)body+=part;
   const form=new URLSearchParams(body);
   if(form.get('revision')!=='synthetic-revision'||form.get('inbound_id')!=='13'){res.writeHead(409);return res.end('{}')}
   clientEnabled=path.endsWith('/enable');clientMutations++;res.writeHead(204);return res.end();
  }
  const data={
   '/api/server-groups':{groups:[{id:1,stable_id:'sg',display_name:'Singapore Servers',country_code:'SG',status:'active',priority:10,panels:[panel]},{id:2,stable_id:'us',display_name:'United States Servers',country_code:'US',status:'active',priority:20,panels:[]}]},
   '/api/panels':[panel],'/api/capacity':{panels:[cap]},'/api/panels/1/capacity':cap,
   '/api/panels/1':{panel,management_url:'https://panel.example.test',auth_method:'session',username:'fixture',revision:'fixture'},
   '/api/panels/1/group':{stable_id:'sg'},'/api/panels/1/inbounds':[inbound],
   '/api/panels/1/sync-status':{settings:{status:'completed'},evidence:{fresh:true,observed_at:new Date().toISOString()}},
   '/api/panels/1/allocation-status':{mode:'active',priority:10,health:'reachable',availability:'available',capacity:cap,inbounds:[{inbound_id:13,accept_new:true,eligible:true,priority:10,availability:'full'}]},
   '/api/panels/1/capacity-alert-settings':[{inbound_id:0,warning_clients:70,cooldown_seconds:900}],
   '/api/health/global':{GlobalStop:false},'/api/health/1':{Fresh:true,PanelStop:false,StopRevision:0,Latest:{API:'reachable',Host:host}},
   '/api/health/1/samples':Array.from({length:7},(_,i)=>({cursor:Math.floor(Date.now()/1000)-i*15,data:{Host:{sampled_at:Math.floor(Date.now()/1000)-i*15,cpu_percent:20+i*2,memory:{used:2**30+i*2**26,total:4*2**30}}}})),
   '/api/server-groups/1/allocation-capacity':{fresh:true,state:'available',effective_capacity:85,existing_clients:7,pending_reservations:1,available_capacity:77,panels:[cap]},
   '/api/server-groups/2/allocation-capacity':{fresh:false,state:'temporarily_unavailable',panels:[]},
   '/api/server-groups/1/allocation/preview':{state:'available',candidate:{panel_id:1,inbound_id:13}},
   '/api/panels/1/inbounds/13/client-catalog':{panel_id:1,inbound_id:13,summary:{total:1,online:1,offline:0,unknown:0},observed_at:new Date().toISOString(),matched:1,clients:[{name:'U-Kyaw',status:clientEnabled?'active':'disabled',ownership:'managed',customer_id:41,customer_name:'U Kyaw',used_bytes:2**30,quota_bytes:10*2**30,remaining_bytes:9*2**30,expiry_ms:2000000000000,device_limit:2,online:'online'}]},
   '/api/panels/1/clients/U-Kyaw':{revision:'synthetic-revision',inbound_ids:[13],enabled:clientEnabled}
  };
  if(Object.hasOwn(data,path))return res.end(JSON.stringify(data[path]));
  res.writeHead(404);return res.end('{}');
 }
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^(?:[a-z0-9.-]+|flags\/[a-z]{2}\.svg)$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.svg')?'image/svg+xml':name.endsWith('.jpg')?'image/jpeg':'text/html');
  let data=await readFile(new URL(name,root));if(name==='index.html')data=Buffer.from(data.toString().replace('<body>','<body><div role="note">Synthetic preview</div>'));res.end(data);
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
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression)};
 await send('Runtime.enable');await send('Page.enable');
 for(const width of [360,768,1024,1440,1920]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/#groups'});
  await wait("document.querySelector('.vpn-group-card')?.textContent.includes('Singapore')");
  for(const page of ['groups','panels','inbounds','clients']){
   await evaluate("location.hash="+JSON.stringify('#'+page));
   await wait("document.querySelector('main h1')?.textContent==="+JSON.stringify({groups:'Server Groups',panels:'Panels',inbounds:'Inbounds',clients:'Clients'}[page]));
   if(page==='groups'){
    await wait("document.querySelector('.vpn-group-grid')?.textContent.includes('7 clients')");
    await wait("[...document.querySelectorAll('.vpn-flag')].every(i=>i.complete && i.naturalWidth>0)");
    await evaluate("document.querySelector('.management-mobile-icon').click()");
    await wait("!!document.querySelector('.vpn-drawer[open] input[type=search]')");
    await evaluate("(()=>{const s=document.querySelector('.vpn-drawer[open] input[type=search]');s.value='Japan';s.dispatchEvent(new Event('input'))})()");
    assert(await evaluate("document.querySelector('.vpn-drawer[open] select[name=country_code]').options.length===2 && document.querySelector('.vpn-drawer[open] select[name=country_code] option[value=JP]')!==null"),'country search');
    await evaluate("document.querySelector('.vpn-drawer[open] > button').click()");
    assert(await evaluate("!!document.querySelector('.vpn-group-card .record-action-grid') && ![...document.querySelectorAll('.vpn-group-card:first-child .record-action-grid button')].some(b=>b.textContent==='Delete')"),'dependent group actions');
    await evaluate("[...document.querySelectorAll('.vpn-group-card:first-child .record-action-grid button')].find(b=>b.textContent==='Edit').click()");
    await wait("!!document.querySelector('.vpn-drawer[open]')");
    await evaluate("document.querySelector('.vpn-drawer[open] > button').click()");
   }
   if(page==='inbounds'){
    await wait("!!document.querySelector('.vpn-toolbar select:nth-of-type(1)')");
    await evaluate("(()=>{const s=[...document.querySelectorAll('.vpn-toolbar select')][1];s.value='1';s.dispatchEvent(new Event('change'))})()");
    await wait("!!document.querySelector('.vpn-toolbar') && document.querySelector('.management-freshness')?.dataset.state==='fresh'");
   }
   if(page==='clients'){
    await wait("!!document.querySelector('.management-header-filter')");
    await evaluate("document.querySelector('.management-header-filter').click()");
    await wait("!!document.querySelector('.vpn-filter-sheet[open] select')");
    await evaluate("(()=>{const s=document.querySelectorAll('.vpn-filter-sheet select')[1];s.value='1';s.dispatchEvent(new Event('change'))})()");
    await wait("[...document.querySelectorAll('.vpn-filter-sheet select')].some(s=>[...s.options].some(o=>o.value==='13'))");
    await evaluate("(()=>{const s=document.querySelectorAll('.vpn-filter-sheet select')[2];s.value='13';s.dispatchEvent(new Event('change'));[...document.querySelectorAll('.vpn-filter-sheet button')].find(b=>b.textContent==='Apply filters').click()})()");
    await wait("document.querySelector('.vpn-client-card')?.textContent.includes('U-Kyaw')");
   }
   if(page==='inbounds'){
    await wait("!!document.querySelector('.vpn-inbound-card .vpn-capacity')");
    await evaluate("document.querySelector('.vpn-inbound-card .vpn-card-title').click()");
    await wait("!!document.querySelector('.vpn-drawer[open]')");
    await evaluate("document.querySelector('.vpn-drawer[open] > button').click()");
   }
   if(page==='panels')await wait("document.querySelectorAll('.vpn-panel-card .spectrum-list-open svg').length===2");
   if(page==='panels'){
    const sizes=await evaluate(`(()=>{const select=document.querySelector('#density'),card=document.querySelector('.vpn-panel-card');const out=[];for(const v of ['compact','standard','comfortable','auto']){select.value=v;select.dispatchEvent(new Event('change'));out.push(parseFloat(getComputedStyle(card).paddingTop))}return out})()`);
    assert(sizes.every(n=>Number.isFinite(n)&&n>0)&&sizes[0]<=sizes[1]&&sizes[1]<=sizes[2],'density spacing '+width+' '+sizes);
   }
   if(width===360&&page==='clients'){
    await wait("[...document.querySelectorAll('.vpn-client-card .record-action-grid button')].some(b=>b.textContent==='Disable client')");
    await evaluate("[...document.querySelectorAll('.vpn-client-card .record-action-grid button')].find(b=>b.textContent==='Disable client').click()");
    await wait("[...document.querySelectorAll('dialog[open] button')].some(b=>b.textContent==='Disable'&&!b.disabled)");
    await evaluate("[...document.querySelectorAll('dialog[open] button')].find(b=>b.textContent==='Disable').click()");
    await wait("[...document.querySelectorAll('dialog[open] button')].some(b=>b.textContent==='Confirm')");
    await evaluate("[...document.querySelectorAll('dialog[open] button')].find(b=>b.textContent==='Confirm').click()");
    await wait("!!document.querySelector('dialog[open] input[type=password]')");
    await evaluate("(()=>{const p=document.querySelector('dialog[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
    await wait("!document.querySelector('dialog[open]') && document.querySelector('.vpn-client-card')?.textContent.includes('disabled')");
    assert.equal(clientMutations,1,'one confirmed synthetic client mutation');
    assert(await evaluate("document.querySelector('.vpn-client-card button').getBoundingClientRect().height>=44"),'mobile client touch target');
    await evaluate("document.querySelector('.management-header-filter').click()");
    assert(await evaluate("document.querySelector('.vpn-filter-sheet').getBoundingClientRect().bottom>=innerHeight-2"),'mobile bottom sheet');
    await evaluate("document.querySelector('.vpn-filter-sheet[open] > button').click()");
   }
   await evaluate("document.querySelector('#theme').value='dark';document.querySelector('#theme').dispatchEvent(new Event('change'))");
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'dark horizontal overflow '+page+' '+width);
   if(page==='panels')assert(await evaluate("(()=>{const g=document.querySelector('.vpn-panel-card .record-action-grid');return !!g&&getComputedStyle(g).display==='grid'&&(innerWidth>720||getComputedStyle(g).gridTemplateColumns.split(' ').length===2)})()"),'panel action grid '+width);
   const contrast=await evaluate(`(()=>{const card=document.querySelector('.vpn-panel-card,.vpn-client-card,.vpn-group-card,.vpn-inbound-card,.vpn-record,.vpn-table tbody tr');if(!card)return false;const s=getComputedStyle(card),c=document.createElement('canvas').getContext('2d');const rgb=v=>{c.clearRect(0,0,1,1);c.fillStyle=v;c.fillRect(0,0,1,1);return [...c.getImageData(0,0,1,1).data]};const lum=a=>a.slice(0,3).map(n=>{n/=255;return n<=.04045?n/12.92:((n+.055)/1.055)**2.4}).reduce((t,n,i)=>t+n*[.2126,.7152,.0722][i],0);let bg=card;while(bg&&rgb(getComputedStyle(bg).backgroundColor)[3]===0)bg=bg.parentElement;if(!bg)return false;const a=lum(rgb(s.color)),b=lum(rgb(getComputedStyle(bg).backgroundColor));return (Math.max(a,b)+.05)/(Math.min(a,b)+.05)>=4.5})()`);
   assert(contrast,'dark card contrast '+page+' '+width);
   if(['panels','clients','groups','inbounds'].includes(page)&&[360,768,1440].includes(width)){
    const shot=await send('Page.captureScreenshot',{format:'png'});
    await writeFile(join(output,'record-'+page+'-'+width+'-dark.png'),Buffer.from(shot.data,'base64'));
   }
   await evaluate("document.querySelector('#theme').value='light';document.querySelector('#theme').dispatchEvent(new Event('change'))");
   assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'light horizontal overflow '+page+' '+width);
   if(['panels','clients','groups','inbounds'].includes(page)&&[360,768,1440].includes(width)){
    const shot=await send('Page.captureScreenshot',{format:'png'});
    await writeFile(join(output,'record-'+page+'-'+width+'-light.png'),Buffer.from(shot.data,'base64'));
   }
   if([360,1440].includes(width)){
    const shot=await send('Page.captureScreenshot',{format:'png'});
    await writeFile(join(output,'vpn-'+page+'-'+width+'.png'),Buffer.from(shot.data,'base64'));
   }
   if(page==='groups'||page==='panels'){
    await evaluate("document.querySelector('.page-head [data-variant=primary]').click()");
    await wait("!!document.querySelector('.vpn-drawer[open] form')");
    await evaluate("document.querySelector('.vpn-drawer[open] > button').click()");
   }
  }
 }
 revoked=true;await evaluate("window.dispatchEvent(new Event('focus'))");
 await wait("!document.querySelector('nav a[href=\"#clients\"]')");
 assert.deepEqual(errors,[]);console.log('VPN UI: five widths, themes, filters, dialogs, revoked navigation and overflow passed');
}finally{
 ws?.close();child.kill();server.close();await new Promise(r=>child.exitCode!==null?r():child.once('exit',r));
 await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}

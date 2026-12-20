// Local synthetic browser verification. Requires an installed Chromium browser.
import {createServer} from 'node:http';
import {readFile,writeFile,mkdir, mkdtemp,rm} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';
const browser=process.env.CONSOLE_BROWSER,output=process.env.CONSOLE_PREVIEWS;
if(!browser||!output)throw Error('Set CONSOLE_BROWSER and CONSOLE_PREVIEWS');
await mkdir(output,{recursive:true});
const root=new URL('./console-ui/',import.meta.url);
let revoked=false,expired=false,missing=false;
const server=createServer(async(req,res)=>{
 const path=new URL(req.url,'http://localhost').pathname;
 if(path.startsWith('/api/')){
  res.setHeader('Content-Type','application/json');
  if(path==='/api/console/session'){
   if(expired){res.writeHead(401);return res.end('{}')}
   return res.end(JSON.stringify({role:revoked?'admin':'owner',csrf:'synthetic',permissions:Object.fromEntries(['customers','keys','renewals','panels','plans','payments','wallet','monitoring','owner','security'].map(p=>[p,!revoked||p==='customers']))}));
  }
  if(path==='/api/health/global')return res.end('{"GlobalStop":false}');
  const data={
   '/api/health/global/alerts':[],
   '/api/panels':[{id:1,name:'Singapore 01',enabled:true}],
   '/api/server-groups':{groups:[{id:1,display_name:'Singapore Servers',country_code:'SG',status:'active',panels:[{id:1}]}]},
   '/api/overview':{panels:[{id:1,status:'connected',online_clients:7,client_counts:{total:43,active:39,expired:3},inbounds:[{total_traffic_bytes:123456789}]}]},
   '/api/capacity':{panels:[{panel_id:1,fresh:true,actual_clients:43,reserved_clients:2,max_panel_clients:85,available_clients:40,inbounds:[{eligible:true,actual_clients:7,reserved_clients:1,max_clients:8}]}]},
   '/api/health':[{Panel:1,Fresh:true,Latest:{State:'healthy',Host:{sampled_at:Math.floor(Date.now()/1000),cpu_percent:28,memory:{used:1024**3,total:4*1024**3},disk:{used:8*1024**3,total:32*1024**3},uptime_seconds:86400,network:{rx_bytes_per_sec:145000,tx_bytes_per_sec:75000}}}}],
   '/api/health/1/samples':Array.from({length:24},(_,i)=>({cursor:Math.floor(Date.now()/1000)-i*5,data:{Metrics:{cpu:20+(i*7)%35,ram:40+i/2,disk:25+i/4,rx:100000+i*3000,tx:60000+i*1000}}})),
   '/api/console/dashboard':{finance:{completed_order_value_mmk:125000,pending_topups:2,ledger_entries:32}},
  };
  const endpoint=path.replace(/\?.*$/,'');
  if(endpoint==='/api/health/1')return res.end(JSON.stringify(missing?{Panel:1,Fresh:false,Latest:{State:'stale'}}:data['/api/health'][0]));
  if(missing&&endpoint==='/api/health')return res.end('[{"Panel":1,"Fresh":false,"Latest":{"State":"stale"}}]');
  if(missing&&endpoint==='/api/health/1/samples')return res.end('[]');
  if(Object.hasOwn(data,endpoint))return res.end(JSON.stringify(data[endpoint]));
  if(path==='/api/recovery/overview')return res.end('{"pending":0,"failed":2}');
  res.writeHead(404);return res.end('{}');
 }
 const name=path==='/console/'?'index.html':path.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.svg')?'image/svg+xml':name.endsWith('.jpg')?'image/jpeg':'text/html');let data=await readFile(new URL(name,root));if(name==='index.html')data=Buffer.from(data.toString().replace('<body>','<body><div role="note">Synthetic preview</div>'));res.end(data)}catch{res.writeHead(404);res.end()}
});
await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
const profile=await mkdtemp(join(tmpdir(),'console-browser-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'],{stdio:'ignore'});
let ws;
try{
 let port;
 for(let i=0;i<100;i++){try{port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port,'browser debugging port unavailable');
 const target=await (await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);
 await new Promise((resolve,reject)=>{ws.onopen=resolve;ws.onerror=reject});
 let id=0;const pending=new Map(),errors=[];
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result)}}else if(m.method==='Runtime.exceptionThrown')errors.push(m.params.exceptionDetails.text)};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>(await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true})).result.value;
 await send('Runtime.enable');await send('Page.enable');
 for(const width of [360,768,1024,1440,1920]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:'http://127.0.0.1:'+server.address().port+'/console/'});
  for(let i=0;i<50;i++){if(await evaluate("!!document.querySelector('#sidebar a')"))break;await new Promise(r=>setTimeout(r,100))}
  assert(await evaluate("!!document.querySelector('#sidebar a')"),'navigation loaded');
  for(let i=0;i<100;i++){if(await evaluate("!!document.querySelector('.dash-card')"))break;await new Promise(r=>setTimeout(r,100))}
  assert(await evaluate("document.querySelector('.dash-grid').textContent.includes('Online clients')"));
  assert(await evaluate("!!document.querySelector('.dashboard-business-grid [data-category=Finance]') && !!document.querySelector('.dashboard-business-grid [data-category=Operations]') && [...document.querySelectorAll('.dash-card h3')].some(x=>x.textContent.includes('Pending operations')) && [...document.querySelectorAll('.dash-card h3')].some(x=>x.textContent.includes('Failed operations'))"),'separate finance and operations '+width);
  assert(await evaluate("document.documentElement.scrollWidth<=innerWidth"),'dashboard overflow '+width);
  if([360,1440].includes(width)){const shot=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'metrics-overview-'+width+'.png'),Buffer.from(shot.data,'base64'))}
  if(width===360)assert(await evaluate("document.documentElement.dataset.grid==='false'"),'cyber grid off by default');
  assert(await evaluate("document.querySelector('.page-head .dash-controls') && [...document.querySelectorAll('.toolbar-action')].filter(b=>b.getClientRects().length).every(b=>b.getAttribute('aria-label') && b.getBoundingClientRect().width>=(innerWidth<=720?44:36) && b.getBoundingClientRect().height>=(innerWidth<=720?44:36)) && document.querySelector('.freshness-info summary').getBoundingClientRect().height>=(innerWidth<=720?44:32)"),'title toolbar targets');
  await evaluate("document.querySelector('.toolbar-action[aria-label=Appearance]').click()");
  assert(await evaluate("document.querySelector('#appearance').open && document.querySelectorAll('.appearance-fields output').length===5"),'toolbar appearance and slider values');
  await evaluate("document.querySelector('#appearance-reset').click()");
  assert(await evaluate("document.documentElement.dataset.grid==='false' && document.querySelector('#card-tint').value==='8'"),'appearance reset');
  if(width===360){
   await evaluate(`(()=>{const c=document.createElement('canvas');c.width=c.height=32;const x=c.getContext('2d');x.fillText('HCM',1,15);const raw=atob(c.toDataURL().split(',')[1]);const bytes=Uint8Array.from(raw,ch=>ch.charCodeAt(0));const dt=new DataTransfer();dt.items.add(new File([bytes],'synthetic.png',{type:'image/png'}));const f=document.querySelector('#watermark-file');f.files=dt.files;f.dispatchEvent(new Event('change'))})()`);
   for(let i=0;i<50;i++){if(await evaluate("document.documentElement.style.getPropertyValue('--watermark-image').includes('data:image/png')"))break;await new Promise(r=>setTimeout(r,100))}
   assert(await evaluate("document.documentElement.style.getPropertyValue('--watermark-image').includes('data:image/png')"),'local watermark loaded');
   await evaluate("document.querySelector('#watermark-remove').click();document.querySelector('#dialog button[value=confirm]').click()");
   for(let i=0;i<50;i++){if(await evaluate("document.documentElement.dataset.watermark==='false'"))break;await new Promise(r=>setTimeout(r,100))}
   assert(await evaluate("document.documentElement.dataset.watermark==='false'"),'watermark removal confirmed');
   await evaluate("document.querySelector('#watermark-enabled').checked=true;document.querySelector('#watermark-enabled').dispatchEvent(new Event('input'))");
  }
  assert(await evaluate("document.querySelector('#appearance').open && document.activeElement.closest('dialog')?.id==='appearance'"),'appearance dialog focus');
  await evaluate("document.querySelector('#grid-enabled').checked=true;document.querySelector('#grid-enabled').dispatchEvent(new Event('input'));document.querySelector('#grid-glass').checked=true;document.querySelector('#grid-glass').dispatchEvent(new Event('input'));document.querySelector('#card-tint').value=16;document.querySelector('#card-tint').dispatchEvent(new Event('input'))");
  if([360,1440].includes(width)){const preview=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'appearance-'+width+'.png'),Buffer.from(preview.data,'base64'))}
  await evaluate("document.querySelector('#appearance form button:last-child').click()");
  assert(await evaluate("document.documentElement.dataset.grid==='true' && document.documentElement.dataset.glass==='true'"),'appearance settings applied');
  await evaluate("document.querySelector('.metric-info').click()");
  assert(await evaluate("document.querySelector('#metric-detail').open"),'metric detail dialog');
  await evaluate("document.querySelector('#metric-detail form button').click()");
  await evaluate("document.querySelector('.dash-controls button').click();document.querySelector('#filter-fields select').value='1';document.querySelector('#filter-fields select').dispatchEvent(new Event('change'));document.querySelector('#dashboard-filter form button').click()");
  for(let i=0;i<100;i++){if(await evaluate("document.querySelectorAll('.spark-button svg').length===4"))break;await new Promise(r=>setTimeout(r,100))}
  assert(await evaluate("document.querySelectorAll('.spark-button svg').length===4 && document.querySelectorAll('.spark-area').length>=4"),'inline observed trends rendered');
  await evaluate("document.querySelector('#grid-enabled').checked=false;document.querySelector('#grid-enabled').dispatchEvent(new Event('input'));document.querySelector('#grid-glass').checked=true;document.querySelector('#grid-glass').dispatchEvent(new Event('input'));document.querySelector('#glass-opacity').value=12;document.querySelector('#glass-opacity').dispatchEvent(new Event('input'))");
  if([360,1440].includes(width)){
   await evaluate("document.querySelector('.spark-button').closest('.dash-section').scrollIntoView({block:'start'})");
   const trends=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'trends-'+width+'.png'),Buffer.from(trends.data,'base64'));
   await evaluate('window.scrollTo(0,0)');
  }
  await evaluate("document.querySelector('.spark-button').click()");
  assert(await evaluate("!!document.querySelector('dialog[open] .chart svg')"),'expanded historical chart');
  await evaluate("document.querySelector('dialog[open] button').click()");
  await evaluate("document.querySelector('.history-details summary').click()");
  assert(await evaluate("document.querySelectorAll('.history-charts .chart svg').length===2"),'expanded detailed charts');
  await evaluate("document.querySelector('.history-details summary').click()");
  for(const density of ['compact','standard','comfortable','auto']){
   await evaluate(`document.querySelector('#density').value='${density}';document.querySelector('#density').dispatchEvent(new Event('change'))`);
   assert(await evaluate('document.documentElement.scrollWidth<=innerWidth'),'density overflow '+width);
  }
  for(const theme of ['light','dark','system']){
   await evaluate("document.querySelector('#theme').value='"+theme+"';document.querySelector('#theme').dispatchEvent(new Event('change'))");
   assert(await evaluate('document.documentElement.scrollWidth<=innerWidth'),'horizontal overflow '+width);
   if(theme!=='system'){
    const expected='hcm-'+(theme==='light'?'pearl':'graphite')+'-'+(width<=720?'mobile':'desktop')+'.jpg';
    assert(await evaluate(`getComputedStyle(document.documentElement).getPropertyValue('--watermark-image').includes('${expected}')`),'theme wallpaper '+expected);
    const contrast=await evaluate(`(()=>{
     const c=document.createElement('canvas');c.width=c.height=1;const ctx=c.getContext('2d',{willReadFrequently:true});
     const lum=rgb=>{const v=rgb.slice(0,3).map(x=>{x/=255;return x<=.04045?x/12.92:((x+.055)/1.055)**2.4});return .2126*v[0]+.7152*v[1]+.0722*v[2]};
     const pixel=()=>[...ctx.getImageData(0,0,1,1).data];let minimum=Infinity,detail='';
     for(const card of document.querySelectorAll('.dash-card'))for(const node of card.querySelectorAll('h3,.dash-value'))for(const backdrop of ['#000','#fff']){
      ctx.fillStyle=backdrop;ctx.fillRect(0,0,1,1);ctx.fillStyle=getComputedStyle(card).backgroundColor;ctx.fillRect(0,0,1,1);const bg=lum(pixel());
      ctx.fillStyle=getComputedStyle(node).color;ctx.fillRect(0,0,1,1);const fg=lum(pixel()),ratio=(Math.max(bg,fg)+.05)/(Math.min(bg,fg)+.05);if(ratio<minimum){minimum=ratio;detail=node.textContent+' over '+backdrop}
     }return {minimum,detail};
    })()`);
    assert(contrast.minimum>=4.5,theme+' dashboard text contrast '+JSON.stringify(contrast));
   }
  }
  await evaluate("document.querySelector('#grid-glass').checked=false;document.querySelector('#grid-glass').dispatchEvent(new Event('input'))");
  if([360,1440].includes(width)){
   await evaluate("document.querySelector('#theme').value='dark';document.querySelector('#theme').dispatchEvent(new Event('change'))");
   const dark=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,'dark-'+width+'.png'),Buffer.from(dark.data,'base64'));
  }
  await evaluate("document.querySelector('#theme').value='light';document.querySelector('#theme').dispatchEvent(new Event('change'))");
  assert(await evaluate(`(()=>{const b=document.querySelector('.toolbar-action'),s=getComputedStyle(b);return s.color==='rgb(24, 39, 55)'&&s.backgroundColor!=='rgba(0, 0, 0, 0)'})()`),'light toolbar contrast');
  if(width>=1024)await evaluate("if(document.body.classList.contains('compact'))document.querySelector('#menu').click()");
  const shot=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(output,'console-'+width+'.png'),Buffer.from(shot.data,'base64'));
  await evaluate("document.querySelector('#menu').click()");
  assert(await evaluate("document.querySelector('#menu').getAttribute('aria-expanded')===(matchMedia('(max-width:720px)').matches||!document.body.classList.contains('compact')?'true':'false')"));
  if(width===360)assert(await evaluate("document.querySelector('#sidebar').classList.contains('open')"));
  await evaluate("document.dispatchEvent(new KeyboardEvent('keydown',{key:'Escape'}))");
  if(width===360)assert(await evaluate("document.activeElement.id==='menu' && !document.querySelector('#sidebar').classList.contains('open')"));
  if(width===768){
   await evaluate("document.querySelector('#menu').click();document.querySelector('nav details summary')?.click()");
   assert(await evaluate("document.querySelector('nav a[aria-label]')!==null"));
  }
 }
 const buttons=await evaluate(`(async()=>{
  const {button,bindAction,setPressed}=await import('/console/buttons.js');
  const icon=button('Refresh metrics',{variant:'icon',icon:'↻'}),toggle=button('Auto',{variant:'toggle'});setPressed(toggle,true);
  if(icon.getAttribute('aria-label')!=='Refresh metrics'||toggle.getAttribute('aria-pressed')!=='true')return false;
  let calls=0,release;const b=button('Save',{variant:'primary'});document.body.append(b);
  bindAction(b,()=>{calls++;return new Promise(r=>release=r)});b.click();b.click();
  if(calls!==1||!b.disabled||b.getAttribute('aria-busy')!=='true')return false;
  release();await new Promise(r=>setTimeout(r,0));if(b.disabled||b.dataset.state!=='success')return false;
  const danger=button('Remove',{variant:'danger'});document.body.append(danger);
  bindAction(danger,()=>calls++,{sensitive:true,confirmation:{title:'Remove?',description:'Confirm removal'}});danger.click();
  document.querySelector('#dialog button[value=cancel]').click();await new Promise(r=>setTimeout(r,0));
  b.remove();danger.remove();return calls===1;
 })()`);
 assert(buttons,'shared button states, duplicate guard and confirmation');
 missing=true;await evaluate("document.querySelector('.management-freshness > button').click()");
 for(let i=0;i<100;i++){if(await evaluate("document.querySelector('.dash-grid')?.textContent.includes('Stale')"))break;await new Promise(r=>setTimeout(r,100))}
 assert(await evaluate("document.querySelector('.dash-grid').textContent.includes('Stale') && !document.querySelector('.spark-button svg')"),'stale and missing history');
 revoked=true;
 await evaluate("location.hash='#settings';window.dispatchEvent(new Event('focus'))");
 for(let i=0;i<50;i++){if(await evaluate("document.querySelector('main').textContent.includes('Unavailable')"))break;await new Promise(r=>setTimeout(r,100))}
 assert(await evaluate("!document.querySelector('nav a[href=\"#settings\"]') && document.querySelector('main').textContent.includes('Unavailable')"));
 expired=true;
 await evaluate("window.dispatchEvent(new Event('focus'))");
 for(let i=0;i<50;i++){if(await evaluate("!!document.querySelector('input[name=password]')"))break;await new Promise(r=>setTimeout(r,100))}
 assert(await evaluate("!!document.querySelector('input[name=password]')"));
 assert.deepEqual(errors,[]);console.log('Browser viewport, themes, navigation and overflow checks passed');
}finally{
 ws?.close();child.kill();server.close();await new Promise(r=>child.once('exit',r));
 await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}

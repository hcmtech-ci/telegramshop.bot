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
  if(req.method==='POST'){
   workflowCalls.push(path);
   if(/^\/api\/console\/keys\/o\/11\/automation\/synthetic-mandate-0001\/revoke$/.test(path)){consentRevoked=true;res.writeHead(204);return res.end()}
   if(path==='/api/security/reauthenticate')return res.end('{}');
   if(path==='/api/console/redeem-batches')return res.end(JSON.stringify({codes:['FREE-SYNTHETIC1','FREE-SYNTHETIC2'],usage_limit:1}));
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
 const wait=async expression=>{for(let i=0;i<100;i++){if(await evaluate(expression))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timed out: '+expression)};
 await send('Runtime.enable');await send('Page.enable');
 for(const width of [360,390,768,1024,1440,1920])for(const theme of ["light","dark"]){
  await send("Emulation.setDeviceMetricsOverride",{width,height:900,deviceScaleFactor:1,mobile:width<600});
  await send("Page.navigate",{url:"http://127.0.0.1:"+server.address().port+"/console/?run="+width+"-"+theme+"#customers"});
  await wait("!!document.querySelector('.shop-card')");
  await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'))");
  await evaluate("(async()=>{const {openKeyIssuance}=await import('/console/key-issuance.js'); const open=title=>{const d=document.createElement('dialog'),h=document.createElement('h2'),content=document.createElement('div'),close=document.createElement('button');d.className='drawer vpn-drawer shop-drawer';h.textContent=title;content.className='vpn-drawer-content';close.textContent='Close';close.onclick=()=>d.close();d.append(h,content,close);document.body.append(d);d.showModal();return {d,content}};window.previewDialog=openKeyIssuance({open,get:async path=>path.includes('allocation-capacity')?{group_id:1,fresh:true,available_capacity:12}:path.includes('plans')?{items:[{id:3,group_id:1,name:'Standard',quota_gb:'10',validity_days:30,device_limit:2,price_mmk:3000,active:1}]}:{items:[{id:1,name:'Singapore Servers',status:'active'}]},post:async(path,data)=>path.endsWith('preview')?{issue_id:9,quote:{plan:'Standard',quota_gb:'10',days:30,devices:2,amount_mmk:3000}}:path.endsWith('confirm')?{status:'completed',order_id:1042,panel_id:8,inbound_id:13}:data.format==='status'?{available:true,preview:data.kind==='direct'?'vless://…':'https://…'}:{value:'synthetic'},verify:async()=>true,permissions:{keys:true,customers:true,panels:true,wallet:true},customer:{id:41,name:'Sample Customer',balance_mmk:12000},csrf:'synthetic'});})()");
  await wait("!!document.querySelector('.key-group:not(:disabled)')");
  await evaluate("document.querySelector('.key-group').click()");
  await wait("!!document.querySelector('.key-body select option[value=\"3\"]')");
  await evaluate("(()=>{const s=document.querySelector('.key-body select');s.value='3';s.dispatchEvent(new Event('change'));})()");
  await evaluate("[...document.querySelectorAll('.key-footer button')].find(b=>b.textContent==='Review').click()");
  await wait("!!document.querySelector('.key-footer button') && document.querySelector('.key-footer').textContent.includes('Confirm issue')");
  await evaluate("[...document.querySelectorAll('.key-footer button')].find(b=>b.textContent==='Confirm issue').click()");
  await wait("!!document.querySelector('.result-credential input[value],.result-credential button:not(:disabled)')");
  assert(await evaluate("document.documentElement.scrollWidth<=innerWidth+1"),"overflow");
  const shot=await send("Page.captureScreenshot",{format:"png"});await writeFile(join(output,"admin-vpn-result-"+width+"-"+theme+".png"),Buffer.from(shot.data,"base64"));
 }
 for(const width of [360,390,768,1024,1440,1920])for(const theme of ["light","dark"]){
  await send("Emulation.setDeviceMetricsOverride",{width,height:900,deviceScaleFactor:1,mobile:width<600});
  await send("Page.navigate",{url:"http://127.0.0.1:"+server.address().port+"/console/?redeem="+width+"-"+theme+"#redeem"});
  await wait("!!document.querySelector('.redeem-card')");
  await evaluate("document.querySelector('#theme').value="+JSON.stringify(theme)+";document.querySelector('#theme').dispatchEvent(new Event('change'));document.querySelector('[aria-label=\"Create redeem codes\"]').click()");
  await wait("!!document.querySelector('.key-workflow[open] .key-footer button')");
  await evaluate("[...document.querySelectorAll('.key-workflow .key-footer button')].find(b=>b.textContent==='Review batch').click()");
  await wait("document.querySelector('#dialog')?.open");
  await evaluate("document.querySelector('#dialog button[value=confirm]').click()");
  await wait("!!document.querySelector('dialog[open] input[type=password]')");
  await evaluate("(()=>{const p=document.querySelector('dialog[open] input[type=password]');p.value='synthetic';p.form.requestSubmit()})()");
  await wait("!!document.querySelector('.key-result-mode .result-credential')");
  const shot=await send("Page.captureScreenshot",{format:"png"});await writeFile(join(output,"admin-redeem-result-"+width+"-"+theme+".png"),Buffer.from(shot.data,"base64"));
  await evaluate("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>{window.copiedBatch=value}}});[...document.querySelectorAll('.key-result-mode button')].find(b=>b.textContent==='Copy all').click()");
  await wait("typeof window.copiedBatch==='string'");
  assert(await evaluate("window.copiedBatch.split('\\n').length===2"),"copy all returns every generated code");
 }
 assert.deepEqual(errors,[]);console.log("Synthetic admin issuance and redeem results verified.");
}finally{
 ws?.close();child.kill();server.close();await new Promise(r=>child.exitCode!==null?r():child.once('exit',r));
 await rm(profile,{recursive:true,force:true,maxRetries:5,retryDelay:200});
}

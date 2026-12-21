import {createServer} from 'node:http';
import {readFile,mkdtemp,mkdir,writeFile,rm} from 'node:fs/promises';
import {spawn} from 'node:child_process';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {fileURLToPath} from 'node:url';
import assert from 'node:assert/strict';
const output=process.env.CONSOLE_PREVIEWS,browser=process.env.CONSOLE_BROWSER;
assert(output&&browser);await mkdir(output,{recursive:true});
let authenticated=false,requireFactor=false,profileData={username:'fixture-owner',display_name:'Synthetic Owner',role:'owner',has_avatar:false};
const permissions=Object.fromEntries(['panels','keys','customers','plans','payments','wallet','renewals','owner','security','monitoring'].map(k=>[k,true]));
const server=createServer(async(req,res)=>{
 const p=new URL(req.url,'http://localhost').pathname;res.setHeader('Cache-Control','no-store');
 if(process.env.CONSOLE_DEBUG)console.log(req.method,p);
 const json=(v,status=200)=>{res.writeHead(status,{'Content-Type':'application/json'});res.end(JSON.stringify(v))};
 if(p==='/login'){let body='';for await(const chunk of req)body+=chunk;if(requireFactor&&new URLSearchParams(body).get('factor')!=='123456')return json({},401);authenticated=true;return json({})}
 if(p==='/logout'){authenticated=false;return json({})}
 if(p.startsWith('/api/')){
  if(!authenticated)return json({},401);
  if(p==='/api/security/reauthenticate'){
   let body='';for await(const chunk of req)body+=chunk;
   if(new URLSearchParams(body).get('password')==='invalid')return json({},401);
   return json({});
  }
  if(p==='/api/console/profile/avatar'){res.setHeader('Content-Type','image/jpeg');return res.end(await readFile(new URL('./console-ui/hcm-graphite-desktop.jpg',import.meta.url)))}
  if(p==='/api/console/session')return json({role:'owner',csrf:'fixture',permissions});
  if(p==='/api/console/profile'){
   if(req.method==='POST'){let body='';for await(const chunk of req)body+=chunk;const params=new URLSearchParams(body);profileData.display_name=params.get('display_name')||profileData.display_name;if(params.get('avatar_mode')==='replace'&&params.get('avatar'))profileData.has_avatar=true;return json({})}
   return json(profileData)
  }
  if(p==='/api/console/shop/transactions')return json({items:[{id:2,customer_name:'Synthetic Customer မြန်မာအမည်',delta_mmk:'1000',reason:'Synthetic adjustment',created:'2026-12-19 11:44'}],total:1,limit:25,offset:0});
  if(p==='/api/console/support')return json([{customer_id:41,name:'Synthetic Customer',unread:true},{customer_id:42,name:'မြန်မာအမည် Long Customer Name',unread:false}]);
  if(p==='/api/console/support/41'||p==='/api/console/support/42')return json([]);
  if(p==='/api/health/global')return json({GlobalStop:false});
  return json({items:[],total:0,limit:25,offset:0});
 }
 const name=p==='/console/'?'index.html':p.replace('/console/','');
 if(!/^[a-z0-9.-]+$/.test(name)){res.writeHead(404);return res.end()}
 try{const data=await readFile(new URL('./console-ui/'+name,import.meta.url));res.setHeader('Content-Type',name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':name.endsWith('.jpg')?'image/jpeg':'text/html');res.end(data)}catch{res.writeHead(404);res.end()}
});
await new Promise(r=>server.listen(0,'127.0.0.1',r));
const dir=await mkdtemp(join(tmpdir(),'hcm-approved-'));
const child=spawn(browser,['--headless','--disable-gpu','--no-first-run','--remote-debugging-port=0','--user-data-dir='+dir,'about:blank'],{stdio:'ignore'});let ws;
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(dir,'DevToolsActivePort'),'utf8')).split('\n')[0]);break}catch{await new Promise(r=>setTimeout(r,100))}}
 assert(port);const target=await(await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j});
 let id=0;const pending=new Map();ws.onmessage=e=>{const m=JSON.parse(e.data),q=pending.get(m.id);if(m.method==='Runtime.exceptionThrown')console.error(m.params.exceptionDetails.exception?.description||m.params.exceptionDetails.text);if(q){pending.delete(m.id);m.error?q.reject(m.error):q.resolve(m.result)}};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id,t=setTimeout(()=>{pending.delete(n);reject(Error('CDP timeout '+method))},15000);pending.set(n,{resolve:r=>{clearTimeout(t);resolve(r)},reject:e=>{clearTimeout(t);reject(e)}});ws.send(JSON.stringify({id:n,method,params}))});
 const evaluate=async expression=>{const r=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value};
 const wait=async expr=>{for(let i=0;i<100;i++){if(await evaluate(expr))return;await new Promise(r=>setTimeout(r,100))}throw Error('Timeout '+expr)};
 const click=async label=>{const expr='[...document.querySelectorAll("button,summary,a")].find(n=>(n.querySelector(".compact-settings-copy strong")?.textContent||n.textContent.trim())==='+JSON.stringify(label)+'&&n.getClientRects().length)';await wait('!!('+expr+')');await evaluate('('+expr+').click()')};
 const base='http://127.0.0.1:'+server.address().port+'/console/';
 const shot=async(name,width,theme)=>{const bounds=await evaluate('(()=>{const d=document.querySelector("dialog[open]");return [document.documentElement.scrollWidth,d?d.scrollWidth-d.clientWidth:0]})()');assert(bounds[0]<=width+1&&bounds[1]<=1,JSON.stringify(bounds));if(process.env.CONSOLE_FINAL_AUDIT&&(!['appearance-selected','edit-profile-selected','security-verification'].includes(name)||![360,1440].includes(width)))return;const s=await send('Page.captureScreenshot',{format:'png'});await writeFile(join(output,name+'--'+width+'--'+theme+'.png'),Buffer.from(s.data,'base64'))};
 await send('Page.enable');await send('Runtime.enable');
 for(const width of (process.env.CONSOLE_FINAL_AUDIT?[360,390,768,1024,1440,1920]:[360,768,1440]))for(const theme of ['light','dark']){
  console.log('Checking',width,theme);
  await send('Emulation.setDeviceMetricsOverride',{width,height:850,deviceScaleFactor:1,mobile:width<=390});
  authenticated=false;await send('Page.navigate',{url:base+'?case='+width+theme});await wait('!!document.querySelector(".signin-form")');
  await evaluate('document.documentElement.dataset.theme='+JSON.stringify(theme));
  await evaluate('document.querySelector("#theme").value='+JSON.stringify(theme)+';document.querySelector("#theme").dispatchEvent(new Event("change"))');
  assert(await evaluate('getComputedStyle(document.querySelector("header")).display==="none" && !document.querySelector("#sidebar a")'));
  assert(await evaluate('document.querySelector(".signin-form button[type=submit]").dataset.actionTone==="teal"'));
  await shot('signin',width,theme);
  requireFactor=theme==='dark';
  await evaluate('document.querySelector("#signin-username").value="fixture";document.querySelector("#signin-password").value="fixture";document.querySelector("#signin-factor").value='+JSON.stringify(requireFactor?'123456':'')+';document.querySelector(".signin-form").requestSubmit()');
  await wait('document.body.classList.contains("auth-workspace")');
  await send('Page.navigate',{url:base+'#profile'});await wait('!!document.querySelector(".system-workspace button")');
  await click('Edit profile');await wait('!!document.querySelector(".image-picker-avatar")');
  const doc=await send('DOM.getDocument'),fileNode=await send('DOM.querySelector',{nodeId:doc.root.nodeId,selector:'dialog[open] input[type=file]'});
  assert(fileNode.nodeId);await send('DOM.setFileInputFiles',{nodeId:fileNode.nodeId,files:[fileURLToPath(new URL('./console-ui/hcm-graphite-desktop.jpg',import.meta.url))]});
  await wait('!!document.querySelector("dialog[open] .image-picker-preview img")');
  assert(await evaluate('document.querySelector("dialog[open] .image-picker-name").textContent==="hcm-graphite-desktop.jpg"'));
  await shot('edit-profile-selected',width,theme);
  await evaluate('document.querySelector("dialog[open] input[name=display_name]").value="Unsaved draft";window.dispatchEvent(new Event("focus"))');
  await new Promise(r=>setTimeout(r,200));assert(await evaluate('document.querySelector("dialog[open] input[name=display_name]").value==="Unsaved draft"'));
  await evaluate('document.querySelector("dialog[open] input[type=checkbox]").click()');
  assert(await evaluate('document.querySelector("dialog[open] .image-picker-name").textContent==="Default image"'));
  await evaluate('document.querySelector("dialog[open]").close()');
  await click('Edit profile');await wait('!!document.querySelector("dialog[open] input[name=display_name]")');
  assert(await evaluate('document.querySelector("dialog[open] input[type=file]").files.length===0'));
  const savedDoc=await send('DOM.getDocument'),savedFile=await send('DOM.querySelector',{nodeId:savedDoc.root.nodeId,selector:'dialog[open] input[type=file]'});
  await send('DOM.setFileInputFiles',{nodeId:savedFile.nodeId,files:[fileURLToPath(new URL('./console-ui/hcm-graphite-desktop.jpg',import.meta.url))]});
  await evaluate('document.querySelector("dialog[open] input[name=display_name]").value="Updated Owner";document.querySelector("dialog[open] form").requestSubmit()');
  await wait('!!document.querySelector("dialog[open] input[type=password]")');
  await wait('!!document.querySelector(".security-verification [data-action-tone=teal]")');
  await wait('document.activeElement===document.querySelector(".security-verification input[autocomplete=current-password]")');
  assert(await evaluate('document.querySelector(".security-verification .verification-footer button").textContent==="Cancel"'));
  await shot('security-verification',width,theme);
  await evaluate('document.querySelector(".security-verification .floating-password-toggle").click()');
  assert(await evaluate('document.querySelector(".security-verification input[autocomplete=current-password]").type==="text"'));
  await evaluate('document.querySelector(".security-verification .floating-password-toggle").click()');
  await evaluate('(()=>{const p=document.querySelector(".security-verification input[type=password]");p.value="invalid";p.form.requestSubmit()})()');
  await wait('!!document.querySelector(".security-verification [role=alert]")?.textContent.includes("failed")');
  await evaluate('(()=>{const p=document.querySelector("dialog[open] input[type=password]");p.value="fixture";p.form.requestSubmit()})()');
  await wait('!document.querySelector("dialog[open]")');
  assert.equal(profileData.display_name,'Updated Owner');
  assert(profileData.has_avatar);await wait('!!document.querySelector("#profile .profile-avatar img")');
  await send('Page.navigate',{url:'about:blank'});
  await send('Page.navigate',{url:base+'#transactions'});await wait('!!document.querySelector(".compact-record-title,.shop-card-title")');
  await evaluate('document.querySelector(".compact-record-title,.shop-card-title").click()');
  await wait('!!document.querySelector("dialog[open] .detail-tile")');
  assert(await evaluate('document.querySelector("dialog[open] .detail-tile[data-tone=positive]").textContent.includes("+")'));
  await shot('transaction-details',width,theme);
  await send('Page.navigate',{url:base+'#support'});await wait('!!document.querySelector(".support-inbox-card")');
  assert(await evaluate('document.querySelectorAll(".support-inbox-card").length===2'));
  await shot('support-inbox',width,theme);
  const layout=await evaluate('(()=>{const c=document.querySelector(".support-inbox-card"),a=c.querySelector(".support-inbox-heading").getBoundingClientRect(),b=c.querySelector("button").getBoundingClientRect();return [a.top,a.bottom,b.top,b.bottom,c.getBoundingClientRect().height]})()');
  assert(width<640?layout[2]>=layout[1]-1:Math.abs((layout[0]+layout[1])-(layout[2]+layout[3]))<5,JSON.stringify(layout));
  const icons=await evaluate('[...document.querySelectorAll("#sidebar a .ui-icon")].map(n=>[n.dataset.icon,n.querySelector("path").getAttribute("d")])');
  assert(icons.length>=25);assert.equal(new Set(icons.map(x=>x[1])).size,icons.length);
  if(width===360)await evaluate('document.querySelector("#menu").click()');
  await evaluate('document.querySelectorAll("#sidebar details").forEach(d=>d.open=true);document.querySelector("#sidebar").scrollTop=0');
  await shot('navigation-icons',width,theme);
  await evaluate('document.querySelector("#sidebar").scrollTop=10000');
  await shot('navigation-icons-lower',width,theme);
  if(width===360)await evaluate('document.querySelector("#menu").click()');
  await evaluate('document.querySelector("#profile").open=true;document.querySelector("#appearance-open").click()');
  await wait('!!document.querySelector("#appearance[open]")');
  assert(await evaluate('document.querySelectorAll("#appearance .appearance-group").length===4 && document.querySelectorAll("#appearance-close").length===1'));
  await shot('appearance',width,theme);
  const appearanceDoc=await send('DOM.getDocument'),appearanceFile=await send('DOM.querySelector',{nodeId:appearanceDoc.root.nodeId,selector:'#watermark-file'});
  await send('DOM.setFileInputFiles',{nodeId:appearanceFile.nodeId,files:[fileURLToPath(new URL('./console-ui/hcm-graphite-desktop.jpg',import.meta.url))]});
  await wait('document.querySelector("#appearance .image-picker-name").textContent==="hcm-graphite-desktop.jpg"');
  await evaluate('document.querySelector("#appearance .appearance-fields").scrollTop=10000');
  await shot('appearance-selected',width,theme);
  assert(await evaluate('(()=>{const d=document.querySelector("#appearance"),f=d.querySelector("form").getBoundingClientRect(),r=d.getBoundingClientRect();return f.bottom<=r.bottom+1&&f.top>=r.top})()'));
  await evaluate('document.querySelector("#grid-brightness").value=110;document.querySelector("#grid-brightness").dispatchEvent(new Event("input"))');
  assert(await evaluate('document.querySelector("output[for=grid-brightness]").value==="110%"'));
  await evaluate('document.querySelector("#appearance form button:last-child").click()');
  // Browser-only fixture exercises the shared action styles without invoking actions.
  await evaluate(`(()=>{const d=document.createElement('dialog');d.id='action-color-fixture';
   d.style.cssText='width:min(620px,calc(100vw - 24px));max-width:calc(100vw - 24px);max-height:90dvh;overflow:auto';
   const h=document.createElement('h2');h.textContent='Semantic actions · test fixture';d.append(h);
   for(const [label,tone] of [['Save','teal'],['Add','green'],['Edit','blue'],['Reset','amber'],['Delete','red'],['Unlimited','purple'],['Cancel','gray']]){
    const row=document.createElement('p');row.style.cssText='display:flex;gap:8px;flex-wrap:wrap;margin:5px 0';
    for(const variant of ['primary','outline']){const b=document.createElement('button');b.type='button';b.dataset.variant=variant;b.textContent=label;row.append(b)}
    d.append(row)
   }document.body.append(d);d.showModal()})()`);
  await wait('document.querySelectorAll("#action-color-fixture [data-action-tone]").length===14');
  const tones=await evaluate('[...document.querySelectorAll("#action-color-fixture button")].map(b=>b.dataset.actionTone)');
  assert.deepEqual(tones,['teal','teal','green','green','blue','blue','amber','amber','red','red','purple','purple','gray','gray']);
  const contrasts=await evaluate(`(()=>{const c=document.createElement('canvas');c.width=c.height=1;const x=c.getContext('2d');
   const rgb=s=>{x.clearRect(0,0,1,1);x.fillStyle=s;x.fillRect(0,0,1,1);return [...x.getImageData(0,0,1,1).data].slice(0,3)};
   const lum=a=>a.map(v=>v/255).map(v=>v<=.04045?v/12.92:((v+.055)/1.055)**2.4).reduce((s,v,i)=>s+v*[.2126,.7152,.0722][i],0);
   return [...document.querySelectorAll('#action-color-fixture button')].map(b=>{const s=getComputedStyle(b),a=lum(rgb(s.color)),z=lum(rgb(s.backgroundColor));return (Math.max(a,z)+.05)/(Math.min(a,z)+.05)})})()`);
  assert(contrasts.every(c=>c>=4.5),JSON.stringify(contrasts));
  await shot('semantic-actions',width,theme);
  await evaluate('document.querySelector("#action-color-fixture").close();document.querySelector("#action-color-fixture").remove()');
  authenticated=false;await evaluate('window.dispatchEvent(new Event("focus"))');await wait('!!document.querySelector(".signin-form")');
 }
 console.log('Passed 6 responsive/theme sign-in and profile cases, draft refresh, removal preview and session expiry.');
}finally{ws?.close();child.kill();await new Promise(r=>server.close(r));await rm(dir,{recursive:true,force:true,maxRetries:5,retryDelay:200})}

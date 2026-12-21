// Local-only synthetic browser checks. No Telegram or panel connection.
import {createServer} from "node:http";
import {readFile,writeFile,mkdir,mkdtemp,rm} from "node:fs/promises";
import {spawn} from "node:child_process";
import {tmpdir} from "node:os";
import {join} from "node:path";
import assert from "node:assert/strict";
const browser=process.env.CONSOLE_BROWSER,output=process.env.CONSOLE_PREVIEWS;
if(!browser||!output)throw Error("Set CONSOLE_BROWSER and CONSOLE_PREVIEWS");
await mkdir(output,{recursive:true});
const data={
 session:{name:"Synthetic Customer",telegram_id:"123456",balance_mmk:"12000",csrf_token:"test",session_token:"test"},
 wallet:{balance_mmk:"12000"},keys:[{kind:"order",id:7,order_id:1042,plan:"Sample 10 GB",country_code:"SG"}],
 "keys/order/7":{subscription_url:"https://example.invalid/sub",uri:"vless://synthetic"},
 "keys/order/7/usage":{state:"verified",enabled:true,quota_bytes:10737418240,used_bytes:2147483648,expiry_ms:Date.now()+86400000},
 "keys/order/7/renewal-plans":[{id:3,group_id:1,name:"Sample",quota_gb:"10",validity_days:30,device_limit:2,price_mmk:5000}],
 automation:{csrf_token:"test",consent_revision:"e07-v1",mandates:[]},
 groups:[{id:1,name:"Singapore Servers",country_code:"SG",state:"available",available:12}],
 "server-groups/1/plans":[{id:3,group_id:1,name:"Sample",quota_gb:"10",validity_days:30,device_limit:2,price_mmk:5000}],
 "wallet-history":[{id:1,delta_mmk:"12000",at:"2026-01-01T00:00:00Z"}],
 topups:[{id:1,amount_mmk:"1000",status:"pending",at:"2026-01-01T00:00:00Z"}],
 "payment-accounts":[{id:1,name:"Sample KBZPay",number:"000000",instructions:"Synthetic",has_qr:false}],
 support:[{id:1,body:"Synthetic support message",delivery:"received",at:"2026-01-01T00:00:00Z"}]
};
const server=createServer(async(req,res)=>{
 res.setHeader("Cache-Control","no-store");
 const p=new URL(req.url,"http://localhost").pathname;
 if(p.startsWith("/api/mini/")){
  res.setHeader("Content-Type","application/json");const k=p.slice(10);
  if(req.method==="POST" && k==="automation/mandates"){
   let body="";for await(const chunk of req)body+=chunk;
   const input=JSON.parse(body);
   if(req.headers["x-csrf-token"]!=="test" || !input.consent || input.kind!=="renewal" || data.automation.mandates.length){res.writeHead(409);return res.end("{}");}
   data.automation.mandates.push({id:"synthetic-mandate-0001",key_kind:input.key_kind,key_id:input.key_id,state:"active"});
   res.writeHead(201);return res.end(JSON.stringify({state:"active"}));
  }
  if(req.method==="POST" && k==="automation/mandates/synthetic-mandate-0001/revoke"){
   if(req.headers["x-csrf-token"]!=="test"){res.writeHead(403);return res.end("{}");}
   data.automation.mandates=[];res.writeHead(204);return res.end();
  }
  if(Object.hasOwn(data,k))return res.end(JSON.stringify(data[k]));res.writeHead(404);return res.end("{}");
 }
 if(p==="/mini/mock-telegram.js"){res.setHeader("Content-Type","text/javascript");return res.end("window.Telegram={WebApp:{initData:'synthetic',colorScheme:'light',ready(){},expand(){},onEvent(){}}}");}
 const name=p==="/mini/"?"index.html":p.replace("/mini/","");
 if(!/^[a-z0-9./-]+$/.test(name)||name.includes("..")){res.writeHead(404);return res.end();}
 try{let buf=await readFile(new URL((name.startsWith("flags/")?"./console-ui/":"./mini-ui/")+name,import.meta.url));
  if(name==="index.html")buf=Buffer.from(buf.toString().replace("https://telegram.org/js/telegram-web-app.js","/mini/mock-telegram.js"));
  res.setHeader("Content-Type",name.endsWith(".js")?"text/javascript":name.endsWith(".css")?"text/css":name.endsWith(".svg")?"image/svg+xml":"text/html");res.end(buf);
 }catch{res.writeHead(404);res.end();}
});
await new Promise(r=>server.listen(0,"127.0.0.1",r));
const dir=await mkdtemp(join(tmpdir(),"hcm-f08-"));
const child=spawn(browser,["--headless","--disable-gpu","--no-first-run","--remote-debugging-port=0","--user-data-dir="+dir,"about:blank"],{stdio:"ignore"});
let ws;
try{
 let port;for(let i=0;i<100;i++){try{port=Number((await readFile(join(dir,"DevToolsActivePort"),"utf8")).split("\n")[0]);break;}catch{await new Promise(r=>setTimeout(r,100));}}
 assert(port,"browser debugging port");
 const target=await (await fetch("http://127.0.0.1:"+port+"/json/new?about:blank",{method:"PUT"})).json();
 ws=new WebSocket(target.webSocketDebuggerUrl);await new Promise((r,j)=>{ws.onopen=r;ws.onerror=j;});
 let id=0;const pending=new Map(),errors=[];
 ws.onmessage=e=>{const m=JSON.parse(e.data);if(m.id){const p=pending.get(m.id);if(p){pending.delete(m.id);m.error?p.reject(m.error):p.resolve(m.result);}}else if(m.method==="Runtime.exceptionThrown")errors.push(m.params.exceptionDetails.text);};
 const send=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});ws.send(JSON.stringify({id:n,method,params}));});
 const ev=async expression=>(await send("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true})).result.value;
 const wait=async expression=>{for(let i=0;i<100;i++){if(await ev(expression))return;await new Promise(r=>setTimeout(r,100));}throw Error("Timed out "+expression);};
 await send("Runtime.enable");await send("Page.enable");
 for(const width of [360,768,1440]){
  await send("Emulation.setDeviceMetricsOverride",{width,height:850,deviceScaleFactor:1,mobile:width===360});
  await send("Page.navigate",{url:"http://127.0.0.1:"+server.address().port+"/mini/"});
  await wait("!!document.querySelector('.wallet-hero') && !!document.querySelector('nav button[aria-current=page]')");
  for(const preset of ["pearl","aurora","indigo"]){
  for(const theme of ["light","dark"]){
   await ev("preset="+JSON.stringify(preset)+";theme="+JSON.stringify(theme)+";appearance()");
   assert(await ev("document.documentElement.dataset.preset==="+JSON.stringify(preset)),"preset");
   assert(await ev("!!document.querySelector('.wallet-hero') && document.querySelectorAll('.quick-action').length===4"),"home hierarchy");
   assert(await ev("document.querySelector('.key-summary .key-id').textContent.includes('1042')"),"actual order metadata");
   assert(await ev("document.documentElement.scrollWidth<=innerWidth"),"overflow "+width);
   if(width===360||width===1440){const shot=await send("Page.captureScreenshot",{format:"png"});await writeFile(join(output,"f08-"+preset+"-"+width+"-"+theme+".png"),Buffer.from(shot.data,"base64"));}
  }
  }
  await ev("settingsDialog()");
  await wait("!!document.querySelector('dialog[open] select')");
  await ev("(()=>{const s=document.querySelectorAll('dialog select');document.querySelector('dialog input[name=preset][value=pearl]').click();s[s.length-1].value='system';document.querySelector('dialog form').requestSubmit();})()");
  await wait("localStorage.getItem('hcm-mini-preset')==='pearl' && localStorage.getItem('hcm-mini-theme')==='system'");
  assert(await ev("document.documentElement.dataset.preset==='pearl'"),"saved appearance");
  await send("Page.reload");await wait("!!document.querySelector('.wallet-hero')");
  assert(await ev("document.documentElement.dataset.preset==='pearl' && theme==='system'"),"reloaded appearance");
  for(const p of ["shop","keys","wallet","profile"]){
   await ev("navigate("+JSON.stringify(p)+")");
   await wait("page==="+JSON.stringify(p)+" && !document.querySelector('main .notice')");
   assert(await ev("document.documentElement.scrollWidth<=innerWidth"),"overflow "+p);
   assert(await ev("document.querySelector('main h1')?.textContent===t("+JSON.stringify(p)+")"),"screen "+p);
  }
  await ev("navigate('home')");
  await wait("document.querySelector('.auto-switch')?.getAttribute('aria-checked')==='false'");
  await ev("document.querySelector('.auto-switch').click()");
  await wait("!!document.querySelector('dialog[open] .renew-terms')");
  assert(await ev("document.querySelector('.renew-terms').textContent.includes('5,000 MMK')"),"renewal price");
  await ev("(()=>{const f=document.querySelector('dialog form');f.querySelector('input[type=checkbox]').checked=true;f.requestSubmit();})()");
  await wait("document.querySelector('.auto-switch')?.getAttribute('aria-checked')==='true'");
  await send("Page.reload");await wait("document.querySelector('.auto-switch')?.getAttribute('aria-checked')==='true'");
  await ev("document.querySelector('.auto-switch').click()");
  await wait("document.querySelector('.auto-switch')?.getAttribute('aria-checked')==='false'");
  assert.equal(data.automation.mandates.length,0,"revoked consent");
  await ev("supportDialog()");
  await wait("!!document.querySelector('dialog[open] form textarea')");
  await ev("closeMiniDialog()");
  await ev("navigate('home')");
  await wait("!!document.querySelector('.view-all-keys')");
  assert(await ev("getComputedStyle(document.querySelector('.quick-action')).gridTemplateRows.length>0"),"quick action alignment");
  await ev("document.querySelector('.key-summary .detail-link').click()");
  await wait("!!document.querySelector('dialog[open] .stack button')");
  await ev("closeMiniDialog()");
  await ev("navigate('shop')");await ev("selectedGroup={id:1,name:'Singapore Servers'};navigate('shop')");
  await wait("document.querySelector('main').textContent.includes('Sample')");
  await ev("Array.from(document.querySelectorAll('main button')).find(b=>b.textContent===t('preview'))?.click()");
  await wait("document.querySelector('dialog[open]')!==null");
 }
 assert.deepEqual(errors,[]);console.log("F08 synthetic browser checks passed: 360, 768, 1440px; three presets, Light/Dark and navigation.");
}finally{ws?.close();child.kill();server.close();await new Promise(r=>setTimeout(r,500));await rm(dir,{recursive:true,force:true,maxRetries:5});}

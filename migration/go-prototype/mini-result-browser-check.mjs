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
data["orders/1042"]={status:"completed",group_name:"Singapore Servers",country_code:"SG",plan:"Sample 10 GB",quota_gb:"10",validity_days:30,device_limit:2,amount_mmk:"5000",expiry_ms:Date.now()+2592000000};
data["keys/order/1042"]=data["keys/order/7"];
let mutations=0;
const server=createServer(async(req,res)=>{
 res.setHeader("Cache-Control","no-store");
 const url=new URL(req.url,"http://localhost"),p=url.pathname;
 if(p.startsWith("/api/mini/")){
  res.setHeader("Content-Type","application/json");const k=p.slice(10);
  if(req.method==="POST")mutations++;
  if(req.method==="POST"&&k==="keys/order/7/renewals")return res.end(JSON.stringify({status:"pending",renewal_id:"23"}));
  if(req.method==="POST"&&k==="redeem")return res.end(JSON.stringify({status:"completed"}));
  if(k==="keys/order/7"||k==="keys/order/1042"){
   if(url.searchParams.get("preview")==="1")return res.end(JSON.stringify({direct:{available:true,preview:"vless://…"},subscription:{available:true,preview:"https://…"}}));
  }
  if(k==="keys/order/7/qr"||k==="keys/order/1042/qr"){
   res.setHeader("Content-Type","image/png");return res.end(Buffer.from("iVBORw0KGgoAAAANSUhEUgAAAQAAAAEAAQMAAABmvDolAAAABlBMVEX///8AAABVwtN+AAABUUlEQVR42uyYvZHlIBCEPxUGJiEQCqm90AiFEDAxVOorDbyt3dp75x+jNqXPouane3j06NGjf0mmkzjiSOqp5fnltRdwAYQzaABJarkBFHfAIZ3hJEojyYAsVb/AgCR1fANhRA3SvgDArAepp4+Nszuw5mQYccSePg/S3YEvxREl9c/7cW/gOq7jDCfvAdEgV0rdDDhWY9gjWD00oOjlDJhdcQJEdVIjtyK5Aw5dzL+6/+sG+FEwPgAjwvTNHchSK3U74NB13AVhU7DPCVFq0csZcM/JuzOmOzCX1DwCVi8zJEWZWq74A77s4oiD1JMxdTsAAHinAzXIqt9csRNguWJY72ShuBZ5A34UDKT1UOANWKlZsr25Guf3sWgPYNmg1CEbgU8gDOJai+T6l9vg9gDATIu2FmdffI+TPoD3kUS2N6WW1X6lxf8fePTokUf9GQD8EYIJHyG3MAAAAABJRU5ErkJggg==","base64"));
  }
  if(req.method==="POST" && k==="checkout"){return res.end(JSON.stringify({order_id:"1042"}));}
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
 for(const width of [360,390,768,1024,1440,1920]){
  await send("Emulation.setDeviceMetricsOverride",{width,height:900,deviceScaleFactor:1,mobile:width<600});
  await send("Page.navigate",{url:"http://127.0.0.1:"+server.address().port+"/mini/"});
  await wait("!!document.querySelector('.wallet-hero')");
  for(const theme of ["light","dark"]){
   await ev("lang='en';theme="+JSON.stringify(theme)+";preset='aurora';appearance();selectedGroup={id:1,name:'Singapore Servers'};navigate('shop')");
   await wait("!!document.querySelector('main .section .card button.primary')");
   await ev("Array.from(document.querySelectorAll('main button')).find(b=>b.textContent===t('preview')).click()");
   await wait("!!document.querySelector('dialog[open] form')");
   await ev("document.querySelector('dialog form').requestSubmit()");
   await wait("!!document.querySelector('.customer-result') && !!document.querySelector('.customer-credential-line button:not(:disabled)')");
   assert(await ev("document.querySelector('#dialog-title').textContent===t('purchaseSuccess')"),"confirmed purchase");
   assert(await ev("document.documentElement.scrollWidth<=innerWidth"),"overflow");
   const shot=await send("Page.captureScreenshot",{format:"png"});await writeFile(join(output,"purchase-result-"+width+"-"+theme+".png"),Buffer.from(shot.data,"base64"));
   await ev("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>{window.copiedFixture=value}}});document.querySelector('.customer-credential-line button').click()");
   await wait("window.copiedFixture==='vless://synthetic'");
   assert(await ev("document.querySelector('.customer-credential-line input').value==='vless://…'"),"masked preview");
   const beforeReads=mutations;
   await ev("closeMiniDialog();navigate('keys')");
   await wait("!!document.querySelector('.key-summary .good')");
   const capture=async name=>{const shot=await send("Page.captureScreenshot",{format:"png"});await writeFile(join(output,name+"-"+width+"-"+theme+".png"),Buffer.from(shot.data,"base64"));};
   await capture("my-keys");
   await ev("document.querySelector('.key-detail-link').click()");
   await wait("!!document.querySelector('.customer-key-detail .customer-action:not(:disabled)')");
   await capture("key-details");
   assert(await ev("!!document.querySelector('.customer-key-detail progress') && document.querySelector('.customer-key-detail').textContent.includes('Remaining data')"),"usage summary");
   await ev("document.querySelectorAll('.customer-credentials .customer-credential-line')[1].querySelector('button').click()");
   await wait("window.copiedFixture==='https://example.invalid/sub'");
   await ev("document.querySelector('.customer-credentials .customer-credential-line button:last-child').click()");
   await wait("!!document.querySelector('.customer-qr-dialog[open] img')?.naturalWidth");
   await capture("key-qr");
   await ev("document.querySelector('.customer-qr-dialog').close();document.querySelector('.customer-key-detail .customer-action-grid button').click()");
   await wait("!!document.querySelector('.customer-guide-dialog[open]')");
   await ev("document.querySelector('.customer-guide-dialog').close();closeMiniDialog()");
   assert.equal(mutations,beforeReads,"key details, copy, QR and guide must not mutate");
   await ev("document.querySelector('.key-detail-link').click()");
   await wait("!!document.querySelector('.customer-key-detail .customer-action-grid button:last-child')");
   await ev("document.querySelector('.customer-key-detail .customer-action-grid button:last-child').click()");
   await wait("!!document.querySelector('#dialog form select')");
   await ev("document.querySelector('#dialog form').requestSubmit()");
   await wait("document.querySelector('#dialog-title').textContent===t('renew') && !!document.querySelector('#dialog .customer-fact')");
   await capture("renewal-result");
   await ev("closeMiniDialog();redeemDialog();document.querySelector('#dialog form input').value='FREE-SYNTHETIC';document.querySelector('#dialog form').requestSubmit()");
   await wait("document.querySelector('#dialog-title').textContent===t('redeem') && !!document.querySelector('#dialog .badge')");
   await capture("redeem-result");
   await ev("closeMiniDialog()");
   assert.equal(mutations,beforeReads+2,"only explicit renewal and redemption submit");
  }
 }
 assert.deepEqual(errors,[]);console.log("F08 synthetic browser checks passed: 360, 768, 1440px; three presets, Light/Dark and navigation.");
}finally{ws?.close();child.kill();server.close();await new Promise(r=>setTimeout(r,500));await rm(dir,{recursive:true,force:true,maxRetries:5});}

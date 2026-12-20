"use strict";
Object.assign(labels.en,{vpnKeyLabel:"VPN Key",subLabel:"Subscription Link (SUB)"});
Object.assign(labels.my,{vpnKeyLabel:"VPN Key",subLabel:"Subscription Link (SUB)"});
Object.assign(labels.en,{dataLabel:"Data",validityLabel:"Validity",paidLabel:"Paid",purchaseSuccess:"Purchase successful",checkStatus:"Check status",copyKey:"Copy key",copySub:"Copy SUB",masked:"Masked"});
Object.assign(labels.my,{dataLabel:"ဒေတာ",validityLabel:"သက်တမ်း",paidLabel:"ပေးချေငွေ",purchaseSuccess:"ဝယ်ယူမှု အောင်မြင်ပါပြီ။",checkStatus:"အခြေအနေစစ်ရန်",copyKey:"Key ကူးယူရန်",copySub:"SUB ကူးယူရန်",masked:"ဖုံးကွယ်ထားသည်"});
function planTerms(p){const unlimited=v=>v===true||v===1||v==='1';return (unlimited(p.unlimited_data)?t('unlimited'):p.quota_gb+' GB')+' · '+(unlimited(p.unlimited_validity)?t('unlimited'):p.validity_days+' '+t('days'));}
const pages=["home","shop","keys","wallet","profile"];
const iconPaths={home:"M3 10 12 3l9 7v10H6v-10 M9 20v-7h6v7",shop:"M4 8h16l-2 12H6L4 8 M8 8V6a4 4 0 0 1 8 0v2",keys:"M14 5a5 5 0 1 0 0 10l2 2h3v3h3v-4l-6-6a5 5 0 0 0-2-5 M10 9h.1",wallet:"M4 7h15v13H4z M4 7l12-4v4 M15 12h5v4h-5z",profile:"M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8 M4 21a8 8 0 0 1 16 0"};
Object.assign(iconPaths,{buy:"M3 4h3l3 12h10l3-9H7 M10 20h.1 M18 20h.1",topup:"M4 7h15v13H4z M4 7l12-4v4 M16 13h5 M18 11v4",redeem:"M3 10h18v4H3z M5 14v7h14v-7 M12 10v11 M12 10C3 10 6 3 9 5c2 1 3 5 3 5s1-4 3-5c3-2 6 5-3 5",support:"M4 14v-3a8 8 0 0 1 16 0v3 M4 12h4v7H5l-1-2z M20 12h-4v7h3l1-2z",calendar:"M4 6h16v15H4z M4 10h16 M8 3v6 M16 3v6"});
function navIcon(p){const ns="http://www.w3.org/2000/svg",svg=document.createElementNS(ns,"svg"),path=document.createElementNS(ns,"path");svg.setAttribute("viewBox","0 0 24 24");svg.setAttribute("aria-hidden","true");path.setAttribute("d",iconPaths[p]);path.setAttribute("fill","none");path.setAttribute("stroke","currentColor");path.setAttribute("stroke-width","1.8");path.setAttribute("stroke-linecap","round");path.setAttribute("stroke-linejoin","round");svg.append(path);return svg;}
let selectedGroup=null;
function nav(){
 $("nav").replaceChildren();
 pages.forEach(p=>{const b=btn("",()=>navigate(p));add(b,navIcon(p),el("span",p==="keys"&&lang==="my"?"Key များ":t(p)));if(p===page)b.setAttribute("aria-current","page");$("nav").append(b);});
 $("nav").setAttribute("aria-label",lang==="my"?"အဓိက လမ်းညွှန်":"Main navigation");
}
async function navigate(p){
 page=p;$("main").dataset.page=p;const g=++generation;nav();$("main").replaceChildren(el("p",t("loading"),"notice"));
 try{const nodes=await ({home,shop,keys,wallet,profile}[p])();if(g===generation)$("main").replaceChildren(...nodes);}
 catch(_){if(g===generation)$("main").replaceChildren(card(el("p",t("error")),btn(t("retry"),()=>navigate(p))));}
}
const heading=k=>el("h1",t(k));
function countryFlag(code){
 if(!/^[A-Z]{2}$/.test(code||""))return null;
 const flag=el("img",null,"country-flag");flag.src="/mini/flags/"+code.toLowerCase()+".svg";flag.alt="";flag.width=28;flag.height=20;flag.onerror=()=>flag.remove();return flag;
}
function quickAction(icon,label,action){
 const b=btn("",action,"quick-action action-"+icon);add(b,navIcon(icon),el("span",t(label)));return b;
}
Object.assign(iconPaths,{
 closeIcon:"M5 5l14 14 M19 5L5 19",
 plans:"M4 4h16v16H4z M8 8h8 M8 12h8 M8 16h5",
 copy:"M8 8h13v13H8z M16 8V3H3v13h5",link:"M10 13a5 5 0 0 0 7 0l4-4a5 5 0 0 0-7-7l-3 3 M14 11a5 5 0 0 0-7 0l-4 4a5 5 0 0 0 7 7l3-3",
 qr:"M3 3h7v7H3z M14 3h7v7h-7z M3 14h7v7H3z M14 14h3v3h-3z M18 18h3v3h-3z M20 13v3 M13 19v2",
 data:"M4 6c0-4 16-4 16 0s-16 4-16 0v12c0 4 16 4 16 0V6 M4 12c0 4 16 4 16 0",
 clock:"M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18 M12 7v5l4 3",
 device:"M3 4h15v12H3z M7 20h8 M10 16v4 M18 10h4v11h-4z",
 guide:"M3 4h7l2 2 2-2h7v15h-7l-2 2-2-2H3z M12 6v15",
 renew:"M20 8a8 8 0 0 0-14-2L3 9 M3 4v5h5 M4 16a8 8 0 0 0 14 2l3-3 M21 20v-5h-5"
});
Object.assign(labels.en,{remainingData:"Remaining data",remainingDays:"Remaining days",setupGuide:"Setup guide",showQR:"Show QR",usedData:"Used data"});
Object.assign(labels.my,{remainingData:"ကျန်ဒေတာ",remainingDays:"ကျန်ရက်",setupGuide:"ချိတ်ဆက်နည်း",showQR:"QR ပြရန်",usedData:"အသုံးပြုထားသောဒေတာ"});
function customerAction(icon,label,action,tone="blue"){
 const b=btn("",action,"customer-action");b.dataset.tone=tone;return add(b,navIcon(icon),el("span",label));
}
function customerFact(label,value,icon,tone){
 const tile=el("div",null,"customer-fact");tile.dataset.tone=tone;
 return add(tile,navIcon(icon),add(el("div"),el("small",label),el("strong",String(value??t("unavailable")))));
}
const customerGB=n=>new Intl.NumberFormat("en-US",{maximumFractionDigits:2}).format(n/1073741824)+" GB";
function customerUsage(usage){
 const box=el("div",null,"customer-usage stack");
 if(usage?.state!=="verified"){box.append(el("small",t("usage")+": "+t("unavailable")));return box;}
 const quota=usage.quota_bytes,used=usage.used_bytes,expiry=usage.expiry_ms;
 if(Number.isFinite(quota)&&Number.isFinite(used)&&quota>0){
  const bar=el("progress");bar.max=quota;bar.value=Math.min(Math.max(used,0),quota);bar.setAttribute("aria-label",t("usage"));
  add(box,add(el("div",null,"usage-line"),el("small",customerGB(used)+" / "+customerGB(quota)),el("small",Math.min(100,Math.round(used/quota*100))+"%")),bar);
 }
 const grid=el("div",null,"customer-fact-grid");
 grid.append(customerFact(t("remainingData"),quota===0?t("unlimited"):Number.isFinite(quota)&&Number.isFinite(used)?customerGB(Math.max(0,quota-used)):t("unavailable"),"data","blue"));
 const days=expiry>0?Math.ceil(Math.max(0,expiry-Date.now())/86400000):null;
 grid.append(customerFact(t("remainingDays"),expiry===0?t("unlimited"):days!=null?days+" "+(lang==="en"&&days===1?"Day":t("days")):t("unavailable"),"clock","amber"));
 box.append(grid);return box;
}
function keyCard(k,usage,automation){
 const name=el("h3",k.plan||(t("keyId")+" #"+k.id));
 const title=add(el("div",null,"key-title"),countryFlag(k.country_code),name);
 const head=row(title);
 const detail=card(head);detail.classList.add("key-summary");
 const hasOrder=k.order_id!=null && String(k.order_id)!=="";
 if(k.plan||hasOrder)detail.append(el("small",(hasOrder?t("orderId"):t("keyId"))+": #"+(hasOrder?k.order_id:k.id),"key-id"));
 if(usage && usage.state==="verified"){
  const state=!usage.enabled?"disabled":usage.expiry_ms>0 && usage.expiry_ms<=Date.now()?"expired":"active";
  head.append(el("span",t(state),"badge "+(state==="active"?"good":"warn")));
  detail.append(customerUsage(usage));
  const expiry=el("small",usage.expiry_ms===0?t("unlimited"):usage.expiry_ms>0?new Date(usage.expiry_ms).toLocaleDateString(lang==="my"?"my-MM":"en-GB",{day:"numeric",month:"short",year:"numeric"}):t("unavailable"));
  detail.append(add(el("div",null,"expiry-line"),navIcon("calendar"),expiry));
 }else{
  head.append(el("span",t("unknown"),"badge"));
  detail.append(el("small",t("usage")+": "+t("unavailable")));
 }
 detail.append(autoToggle(k,automation));
 const open=btn("",async()=>{
  const body=el("div",null,"stack");dialog(t("details"),body);
  try{await keyDetail(k,body);}catch(_){body.replaceChildren(el("p",t("error"))); }
 },"detail-link key-detail-link");
 add(open,el("span",t("details")),el("span","›","chevron"));
 detail.append(open);return detail;
}
function walletHero(balance,actions=null){
 const hero=add(el("section",null,"wallet-hero stack"),add(el("div",null,"wallet-balance"),el("span",t("balance"),"label"),el("div",money(balance),"amount")));
 if(actions)hero.append(actions);return hero;
}
async function home(){
 const [balance,items,automation]=await Promise.all([api("wallet"),api("keys"),api("automation").catch(()=>null)]);
 const recent=el("div",null,"grid home-keys");
 const usages=await Promise.all(items.slice(0,4).map(k=>api("keys/"+k.kind+"/"+k.id+"/usage").catch(()=>null)));
 if(!items.length)recent.append(el("p",t("empty"),"notice"));
 items.slice(0,4).forEach((k,i)=>recent.append(keyCard(k,usages[i],automation)));
 const actions=add(el("div",null,"quick-actions"),quickAction("buy","quickBuy",()=>navigate("shop")),quickAction("topup","quickTopup",topupDialog),quickAction("redeem","quickRedeem",redeemDialog),quickAction("support","quickSupport",supportDialog));
 const walletCard=walletHero(balance.balance_mmk,actions);
 return [heading("home"),walletCard,section(t("keys"),recent,btn(t("viewAllKeys"),()=>navigate("keys"),"detail-link view-all-keys"))];
}
async function shop(){
 const groups=await api("groups"),grid=el("div",null,"grid");
 if(!groups.length)grid.append(el("p",t("empty")));
 groups.forEach(g=>{
  const flag=el("img");flag.src="/mini/flags/"+String(g.country_code).toLowerCase()+".svg";flag.alt="";flag.width=28;flag.height=20;
  const b=btn(t("select"),()=>{selectedGroup=g;return navigate("shop");},"primary");b.disabled=g.state!=="available";
  grid.append(card(row(add(el("div",null,"row"),flag,el("h3",g.name)),el("span",t(g.state),"badge")),el("small",g.available==null?t("unavailable"):t("available")+": "+g.available),b));
 });
 const nodes=[heading("shop"),section(t("groups"),grid)];
 if(selectedGroup&&groups.some(g=>g.id===selectedGroup.id&&g.state==="available")){
  const offers=await api("server-groups/"+selectedGroup.id+"/plans"),plans=el("div",null,"grid");
  if(!offers.length)plans.append(el("p",t("empty")));
  offers.forEach(o=>plans.append(card(el("h3",o.name),el("div",money(o.price_mmk),"amount"),el("small",planTerms(o)+" · "+o.device_limit+" "+t("devices")),btn(t("preview"),()=>purchase(selectedGroup,o),"primary"))));
  nodes.push(section(selectedGroup.name,plans));
 }
 nodes.push(section(t("redeem"),btn(t("redeem"),redeemDialog)));return nodes;
}
function customerCredentialRows(k){
 const host=el("div",null,"customer-credentials stack"),path="keys/"+k.kind+"/"+k.id;
 const availability=api(path+"?preview=1");
 for(const [label,kind,copyLabel,tone,icon] of [["vpnKeyLabel","uri","copyKey","teal","keys"],["subLabel","subscription_url","copySub","blue","link"]]){
  const box=card(),line=el("div",null,"customer-credential-line"),preview=input("text",{readOnly:true,value:"••••••••"}),feedback=el("small");
  box.dataset.tone=tone;add(box,add(el("strong",null,"customer-credential-heading"),navIcon(icon),el("span",t(label))));feedback.setAttribute("role","status");
  preview.setAttribute("aria-label",t(label)+" · "+t("masked"));
  const copy=customerAction("copy",t(copyLabel),async()=>{copy.disabled=true;try{const data=await api(path);if(!data[kind])throw Error();await navigator.clipboard.writeText(data[kind]);feedback.textContent=t("copied");feedback.className="good";}catch(_){feedback.textContent=t("error");feedback.className="bad";}finally{copy.disabled=false;}},"teal");
  const qr=customerAction("qr",t("qr"),()=>customerResultQR(path+"/qr?type="+(kind==="uri"?"config":"subscription"),t(label)),"blue");
  copy.disabled=qr.disabled=true;
  availability.then(data=>{const item=data[kind==="uri"?"direct":"subscription"];if(!item?.available){preview.value=t("unavailable");return;}preview.value=/^(vless|vmess|trojan|ss|https):\/\/…$/.test(item.preview||"")?item.preview:"••••••••";copy.disabled=qr.disabled=false;}).catch(()=>{preview.value=t("unavailable");});
  add(line,preview,copy,qr);add(box,line,feedback);host.append(box);
 }
 return host;
}
async function customerResultQR(path,label){
 const blob=await api(path,{blob:true}),url=URL.createObjectURL(blob),modal=el("dialog",null,"customer-qr-dialog"),img=el("img",null,"qr");
 img.src=url;img.alt=label+" · QR";const close=customerAction("closeIcon",t("close"),()=>modal.close(),"blue");
 const title=el("h2",label+" · QR");title.id="customer-qr-title";modal.setAttribute("aria-labelledby",title.id);
 add(modal,title,img,close);document.body.append(modal);
 modal.addEventListener("close",()=>{img.removeAttribute("src");URL.revokeObjectURL(url);modal.remove();},{once:true});
 modal.showModal();
}
function customerResultCard(info){
 const box=el("div",null,"customer-result stack"),summary=card(),grid=el("div",null,"customer-fact-grid");
 summary.append(add(el("div",null,"customer-result-title"),countryFlag(info.country_code),add(el("div"),el("strong",info.group_name||t("unavailable")),el("small",info.plan||t("unavailable")))),grid);
 for(const [label,value,icon,tone] of [["dataLabel",info.quota,"data","blue"],["validityLabel",info.validity,"calendar","teal"],["expiry",info.expiry,"clock","amber"],["devices",info.devices,"device","purple"],["paidLabel",money(info.amount_mmk),"wallet","green"]]){
  grid.append(customerFact(t(label),value??t("unavailable"),icon,tone));
 }
 box.append(summary);return box;
}
function purchase(g,o){
 const key=nonce();
 formDialog(t("preview"),[card(el("h3",g.name+" · "+o.name),el("div",money(o.price_mmk),"amount"),el("p",planTerms(o)+" · "+o.device_limit+" "+t("devices")),el("small",t("priceChanged")))],t("confirm"),async()=>{
  const result=await post("checkout",{group_id:g.id,group_plan_id:o.id,quoted_price_mmk:o.price_mmk,idempotency_key:key});
  selectedGroup=null;showPurchaseResult(result.order_id);
 });
}
function showPurchaseResult(order){
 if(!/^\d+$/.test(String(order)))return;
 const container=el("div",null,"stack"),status=el("p",t("pending")+" · #"+order,"notice");
 const keysButton=btn(t("keys"),()=>{closeMiniDialog();return navigate("keys");},"primary");
 const check=btn(t("checkStatus"),()=>checkOrder());
 dialog(t("pending"),container,status,check,keysButton);
 let checking=false;
 async function checkOrder(){
  if(checking||!container.isConnected)return;checking=true;check.disabled=true;
  try{
   const v=await api("orders/"+order);
   if(!container.isConnected)return;
   if(v.status==="completed"){
    $("dialog-title").textContent=t("purchaseSuccess");
    const expiry=v.expiry_ms>0?date(v.expiry_ms):v.unlimited_validity?t("unlimited"):t("unavailable");
    const info={...v,quota:v.unlimited_data?t("unlimited"):v.quota_gb+" GB",validity:v.unlimited_validity?t("unlimited"):v.validity_days+" "+t("days"),expiry,devices:v.device_limit};
    container.replaceChildren(customerResultCard(info),customerCredentialRows({kind:"order",id:order}));
    status.remove();check.remove();
   }else if(["failed","cancelled","refunded","rejected"].includes(v.status)){status.textContent=t(v.status)||v.status;check.remove();}
   else status.textContent=t("pending")+" · #"+order;
  }catch(_){status.textContent=t("error");}
  finally{checking=false;check.disabled=false;}
 }
 checkOrder();
}
async function keys(){
 const [items,automation]=await Promise.all([api("keys"),api("automation").catch(()=>null)]),grid=el("div",null,"grid key-grid");
 if(!items.length)grid.append(el("p",t("empty")));
 const slots=items.map(k=>{const slot=el("div",null,"key-slot");slot.append(keyCard(k,null,automation));grid.append(slot);return slot;});
 // Limit concurrent panel reads and stop loading when the user leaves this page.
 const current=generation;let index=0;
 async function hydrate(){
  while(index<items.length && page==="keys" && generation===current){
   const i=index++,k=items[i];
   const usage=await api("keys/"+k.kind+"/"+k.id+"/usage").catch(()=>null);
   if(generation!==current)return;
   slots[i].replaceChildren(keyCard(k,usage,automation));
  }
 }
 Promise.all(Array.from({length:Math.min(4,items.length)},hydrate)).catch(()=>{});
 return [heading("keys"),grid];
}
async function keyDetail(k,parent){
 const path="keys/"+k.kind+"/"+k.id;
 const [usage,automation]=await Promise.all([api(path+"/usage").catch(()=>null),api("automation").catch(()=>null)]);
 const d=el("div",null,"customer-key-detail stack");
 d.append(add(el("div",null,"customer-result-title"),countryFlag(k.country_code),add(el("div"),el("strong",k.plan||t("keyId")),el("small",t("keyId")+" · #"+k.id))));
 if(usage?.state==="verified"){
  const state=!usage.enabled?"disabled":usage.expiry_ms>0 && usage.expiry_ms<=Date.now()?"expired":"active";
  d.append(el("span",t(state),"badge "+(state==="active"?"good":"warn")));
  d.append(customerUsage(usage),customerFact(t("expiry"),usage.expiry_ms===0?t("unlimited"):usage.expiry_ms>0?date(usage.expiry_ms):t("unavailable"),"calendar","teal"));
 }else d.append(el("small",t("usage")+": "+t("unavailable")));
 d.append(customerCredentialRows(k));
 d.append(add(el("div",null,"customer-action-grid"),customerAction("guide",t("setupGuide"),customerSetupGuide,"blue"),customerAction("renew",t("renew"),()=>renewDialog(k),"amber")));
 d.append(autoToggle(k,automation));
 parent.replaceChildren(d);
}
function customerSetupGuide(){
 const modal=el("dialog",null,"customer-qr-dialog customer-guide-dialog");
 const steps=lang==="my"?["Key သို့မဟုတ် SUB ကို ကူးယူပါ။","VPN app တွင် import လုပ်ပါ။","SUB ကို လိုအပ်သည့်အခါ refresh လုပ်ပါ။"]:["Copy your VPN Key or Subscription Link.","Import it into a compatible VPN app.","Refresh the subscription in your app when needed."];
 const list=el("ol");steps.forEach(s=>list.append(el("li",s)));
 add(modal,el("h2",t("setupGuide")),list,btn(t("close"),()=>modal.close(),"customer-action"));
 document.body.append(modal);modal.addEventListener("close",()=>modal.remove(),{once:true});modal.showModal();
}
async function renewDialog(k){
 const path="keys/"+k.kind+"/"+k.id,offers=await api(path+"/renewal-plans");
 if(!offers.length){dialog(t("renew"),el("p",t("unavailable")));return;}
 const s=select(offers.map(o=>[String(o.id),o.name+" · "+money(o.price_mmk)]),String(offers[0].id)),terms=el("p");
 const update=()=>{const o=offers.find(x=>String(x.id)===s.value);terms.textContent=o?planTerms(o)+" · "+o.device_limit+" "+t("devices")+" · "+money(o.price_mmk):"";};s.onchange=update;update();
 formDialog(t("renew"),[field(t("plans"),s),terms],t("confirm"),async()=>{const o=offers.find(x=>String(x.id)===s.value);if(!o)throw Error();const result=await post(path+"/renewals",{group_plan_id:o.id,quoted_price_mmk:o.price_mmk});customerStatusDialog(t("renew"),result.status,result.renewal_id);});
}
// State is always derived from the authenticated server response.
function autoToggle(k,automation){
 const host=el("div",null,"auto-control");
 const kind=k.kind==="order"?"o":"f";
 function render(data){
  const mandate=data?.mandates?.find(m=>m.key_kind===kind&&m.key_id===k.id&&["active","suspended"].includes(m.state));
  const b=el("button",null,"auto-switch");b.type="button";b.setAttribute("role","switch");
  b.setAttribute("aria-label",t("auto")+" · #"+k.id);b.setAttribute("aria-checked",String(!!mandate));
  b.disabled=!data;
  add(b,el("span",t("auto")),el("span",data?(mandate?(mandate.state==="suspended"?t("suspended"):"ON"):"OFF"):t("unavailable"),"switch-state"),el("span",null,"switch-track"));
  b.onclick=()=>run(async()=>{
   if(b.disabled)return;
   if(!mandate){await autoDialog(k,data,refresh);return;}
   b.disabled=true;
   try{await api("automation/mandates/"+encodeURIComponent(mandate.id)+"/revoke",{method:"POST"});toast(t("success"));}
   finally{await refresh();}
  });
  host.replaceChildren(b);
 }
 async function refresh(){
  try{render(await api("automation"));await navigate(page);}catch(_){render(null);throw Error("state unavailable");}
 }
 render(automation);return host;
}
async function autoDialog(k,automation,onSaved){
 const offers=await api("keys/"+k.kind+"/"+k.id+"/renewal-plans");
 if(!offers.length){dialog(t("auto"),el("p",t("unavailable")));return;}
 const plan=select(offers.map(o=>[String(o.id),o.name+" · "+money(o.price_mmk)]),String(offers[0].id));
 const terms=el("p",null,"renew-terms");
 const updateTerms=()=>{const o=offers.find(x=>String(x.id)===plan.value);terms.textContent=o?planTerms(o)+" · "+o.device_limit+" "+t("devices")+" · "+money(o.price_mmk):t("unavailable");};
 plan.onchange=updateTerms;updateTerms();
 const trigger=select([["expiry",t("expiryTrigger")],["quota",t("quotaTrigger")],["expiry_or_quota",t("expiryTrigger")+" / "+t("quotaTrigger")]],"expiry");
 const data=select([["add",t("add")],["replace",t("replace")]],"add"),time=select([["add",t("add")],["replace",t("replace")]],"add");
 const threshold=input("number",{min:1,max:100,value:3,required:true}),budget=input("number",{min:1,required:true,value:offers[0].price_mmk}),count=input("number",{min:1,max:365,value:1,required:true}),consent=input("checkbox",{required:true});
 const hint=el("small",t("daysBefore"));trigger.onchange=()=>hint.textContent=trigger.value==="expiry"?t("daysBefore"):t("percent");const key=nonce();
 formDialog(t("auto"),[field(t("plans"),plan),terms,el("small",t("autoNotice")),field(t("dataPolicy"),data),field(t("timePolicy"),time),field(t("trigger"),trigger),add(el("label"),hint,threshold),field(t("budget"),budget),field(t("count"),count),field(t("consentText"),consent)],t("confirm"),async()=>{
  const o=offers.find(x=>String(x.id)===plan.value);if(!o||!consent.checked)throw Error();
  await jsonPost("automation/mandates",{idempotency_key:key,kind:"renewal",key_kind:k.kind==="order"?"o":"f",key_id:k.id,group_id:o.group_id,group_plan_id:o.id,trigger_kind:trigger.value,trigger_value:Number(threshold.value),frequency_minutes:1440,data_policy:data.value,time_policy:time.value,max_per_execution_mmk:Number(o.price_mmk),spending_limit_mmk:Number(budget.value),max_executions:Number(count.value),notification_enabled:true,consent:true,consent_revision:automation.consent_revision});
  closeMiniDialog();toast(t("success"));await onSaved();
 });
}

"use strict";
const $=id=>document.getElementById(id);
const tg=window.Telegram&&window.Telegram.WebApp;
const frag=new URLSearchParams(location.hash.slice(1));
const init=(tg&&tg.initData)||frag.get("tgWebAppData")||"";
if(location.hash)history.replaceState(null,"",location.pathname+location.search);
if(tg){tg.ready();tg.expand();}
const labels={
en:{home:"Home",shop:"Shop",keys:"My Keys",wallet:"Wallet",profile:"Profile",balance:"Wallet balance",buy:"Buy key",topup:"Top up",support:"Support",redeem:"Redeem code",appearance:"Appearance",language:"Language",theme:"Theme",system:"System",light:"Light",dark:"Dark",close:"Close",loading:"Loading…",empty:"Nothing here yet",unavailable:"Unavailable",error:"Could not load information. Try again.",retry:"Retry",groups:"Server groups",plans:"Plans",select:"Select",preview:"Review",confirm:"Confirm",cancel:"Cancel",days:"Days",devices:"Devices",available:"Available",full:"Full",paused:"Paused",temporarily_unavailable:"Temporarily unavailable",copy:"Copy",copied:"Copied",qr:"Show QR",subscription:"Subscription link",config:"Config key",usage:"Usage",expiry:"Expiry",unlimited:"Unlimited",renew:"Request renewal",auto:"Auto-renewal",revoke:"Revoke consent",consent:"Enable auto-renewal",history:"History",accounts:"KBZPay accounts",amount:"Amount (MMK)",proof:"Payment screenshot",submit:"Submit",pending:"Pending",approved:"Approved",rejected:"Rejected",message:"Message",attachment:"Image (optional)",send:"Send",id:"Telegram ID",open:"Details",trigger:"Trigger",expiryTrigger:"Before expiry",quotaTrigger:"Low data",daysBefore:"Days before expiry",percent:"Remaining percent",budget:"Total spending limit (MMK)",count:"Maximum renewals",consentText:"I agree to renew this key within these limits.",auth:"Open this app from Telegram.",success:"Request recorded",received:"Received",sending:"Sending",sent:"Sent",failed:"Failed",unconfirmed:"Delivery unconfirmed",unknown:"Unknown",revokeConfirm:"Revoke this consent?",priceChanged:"Price and capacity are checked again on confirmation.",issued:"Issued keys"},
my:{home:"ပင်မ",shop:"ဝယ်ယူရန်",keys:"ကျွန်ုပ်၏ Key များ",wallet:"Wallet",profile:"ပရိုဖိုင်",balance:"Wallet လက်ကျန်",buy:"Key ဝယ်ယူရန်",topup:"ငွေဖြည့်ရန်",support:"အကူအညီ",redeem:"Redeem Code",appearance:"အသွင်အပြင်",language:"ဘာသာစကား",theme:"အရောင်ပုံစံ",system:"စနစ်အတိုင်း",light:"အလင်း",dark:"အမှောင်",close:"ပိတ်ရန်",loading:"ဖွင့်နေပါသည်…",empty:"မရှိသေးပါ",unavailable:"မရရှိနိုင်ပါ",error:"အချက်အလက် မရရှိပါ။ ပြန်ကြိုးစားပါ။",retry:"ပြန်ကြိုးစားရန်",groups:"Server Group များ",plans:"အစီအစဉ်များ",select:"ရွေးချယ်ရန်",preview:"စစ်ဆေးရန်",confirm:"အတည်ပြုရန်",cancel:"မလုပ်တော့ပါ",days:"ရက်",devices:"စက်အရေအတွက်",available:"ရရှိနိုင်",full:"ပြည့်နေပါသည်",paused:"ခေတ္တရပ်ထား",temporarily_unavailable:"ယာယီမရရှိနိုင်",copy:"ကူးယူရန်",copied:"ကူးယူပြီးပါပြီ",qr:"QR ပြရန်",subscription:"Subscription Link",config:"Config Key",usage:"အသုံးပြုမှု",expiry:"သက်တမ်းကုန်ရက်",unlimited:"အကန့်အသတ်မရှိ",renew:"သက်တမ်းတိုးရန်",auto:"အလိုအလျောက် သက်တမ်းတိုး",revoke:"ခွင့်ပြုချက်ရုပ်သိမ်းရန်",consent:"ခွင့်ပြုရန်",history:"မှတ်တမ်း",accounts:"KBZPay အကောင့်များ",amount:"ပမာဏ (MMK)",proof:"ငွေလွှဲ Screenshot",submit:"ပို့ရန်",pending:"စောင့်ဆိုင်းဆဲ",approved:"အတည်ပြုပြီး",rejected:"ပယ်ချပြီး",message:"စာသား",attachment:"ဓာတ်ပုံ (ရွေးချယ်နိုင်)",send:"ပို့ရန်",id:"Telegram ID",open:"အသေးစိတ်",trigger:"စတင်မည့်အချိန်",expiryTrigger:"သက်တမ်းမကုန်မီ",quotaTrigger:"ဒေတာနည်းချိန်",daysBefore:"မကုန်မီ ရက်",percent:"ကျန်ရာခိုင်နှုန်း",budget:"စုစုပေါင်းအသုံးစရိတ် (MMK)",count:"အများဆုံးအကြိမ်",consentText:"ကန့်သတ်ချက်များအတိုင်း သက်တမ်းတိုးရန် သဘောတူပါသည်။",auth:"Telegram မှ ဤ App ကို ဖွင့်ပါ။",success:"မှတ်တမ်းတင်ပြီးပါပြီ",received:"လက်ခံပြီး",sending:"ပို့နေဆဲ",sent:"ပို့ပြီး",failed:"မအောင်မြင်",unconfirmed:"ပို့မှုအတည်မပြုရသေး",unknown:"မသိရပါ",revokeConfirm:"ခွင့်ပြုချက်ကို ရုပ်သိမ်းမလား။",priceChanged:"အတည်ပြုချိန်တွင် ဈေးနှုန်းနှင့် နေရာလွတ်ကို ပြန်စစ်ပါမည်။",issued:"ထုတ်ပေးထားသော Key များ"}
};
Object.assign(labels.en,{active:"Active",expired:"Expired",recent:"Recent keys",enabled:"Enabled",disabled:"Disabled",add:"Add",replace:"Replace",dataPolicy:"Data policy",timePolicy:"Validity policy"});
Object.assign(labels.my,{active:"အသုံးပြုနိုင်",expired:"သက်တမ်းကုန်",recent:"မကြာသေးမီ Key များ",enabled:"ဖွင့်ထားသည်",disabled:"ပိတ်ထားသည်",add:"ထပ်ပေါင်းရန်",replace:"အစားထိုးရန်",dataPolicy:"ဒေတာ သတ်မှတ်ချက်",timePolicy:"သက်တမ်း သတ်မှတ်ချက်"});
let preset="indigo",lang="my",theme="system",session,csrf="",page="home",generation=0,urls=[];
try{preset=localStorage.getItem("hcm-mini-preset")||preset;lang=localStorage.getItem("hcm-mini-language")||lang;theme=localStorage.getItem("hcm-mini-theme")||theme;}catch(_){}
if(!labels[lang])lang="my";
if(!["pearl","aurora","indigo"].includes(preset))preset="indigo";
if(!["system","light","dark"].includes(theme))theme="system";
Object.assign(labels.en,{design:"Design",pearl:"Classic Pearl",aurora:"Midnight Aurora",indigo:"Soft Indigo",details:"Key details",viewAllKeys:"View all keys",quickBuy:"Buy",quickTopup:"Top up",quickRedeem:"Redeem",quickSupport:"Support",orderId:"Order ID",keyId:"Key ID",suspended:"Suspended",autoNotice:"Only renew this key within the selected limits. Charges require sufficient wallet balance."});
Object.assign(labels.my,{design:"ဒီဇိုင်း",pearl:"Classic Pearl",aurora:"Midnight Aurora",indigo:"Soft Indigo",details:"Key အသေးစိတ်",viewAllKeys:"Key အားလုံးကြည့်ရန်",quickBuy:"Buy",quickTopup:"Top up",quickRedeem:"Redeem",quickSupport:"Support",orderId:"Order ID",keyId:"Key ID",suspended:"ခေတ္တရပ်ထား",autoNotice:"သတ်မှတ်ချက်များအတွင်း ဤ Key ကိုသာ သက်တမ်းတိုးပါမည်။ Wallet လက်ကျန်လုံလောက်မှ ငွေဖြတ်ပါမည်။"});
const t=k=>labels[lang][k]||labels.en[k]||k;
const el=(tag,text,cls)=>{const n=document.createElement(tag);if(text!=null)n.textContent=String(text);if(cls)n.className=cls;return n;};
const add=(p,...ns)=>{ns.filter(Boolean).forEach(n=>p.append(n));return p;};
const btn=(s,fn,cls)=>{const n=el("button",s,cls);n.type="button";n.onclick=()=>run(fn);return n;};
const card=(...ns)=>add(el("section",null,"card stack"),...ns);
const row=(...ns)=>add(el("div",null,"row"),...ns);
const section=(s,...ns)=>add(el("section",null,"section stack"),el("h2",s),...ns);
const field=(s,n)=>add(el("label",s),n);
const input=(type,props={})=>Object.assign(el("input"),{type},props);
const select=(items,value)=>{const n=el("select");items.forEach(([v,s])=>{const o=el("option",s);o.value=v;n.append(o);});n.value=value;return n;};
const money=n=>n==null?t("unavailable"):new Intl.NumberFormat("en-US").format(Number(n))+" MMK";
const date=n=>{if(!n)return t("unavailable");const d=new Date(n);return isNaN(d)?t("unavailable"):d.toLocaleString(lang==="my"?"my-MM":"en-GB",{dateStyle:"medium",timeStyle:"short"});};
const nonce=()=>crypto.randomUUID();
function appearance(){document.documentElement.dataset.preset=preset;document.documentElement.lang=lang;document.documentElement.dataset.theme=theme==="system"?((tg&&tg.colorScheme)||(matchMedia("(prefers-color-scheme: dark)").matches?"dark":"light")):theme;$("appearance").setAttribute("aria-label",t("appearance"));}
matchMedia("(prefers-color-scheme: dark)").addEventListener("change",appearance);
if(tg&&tg.onEvent)tg.onEvent("themeChanged",appearance);
let timer;
function toast(s){$("toast").textContent=s;clearTimeout(timer);timer=setTimeout(()=>$("toast").textContent="",3200);}
async function run(fn){try{await fn();}catch(_){toast(t("error"));}}
async function api(path,opts={}){
 if(!init)throw Error("auth");
 const headers=new Headers(opts.headers||{});headers.set("X-Telegram-Init-Data",init);if(session)headers.set("X-Mini-Session",session.session_token);
 if(opts.method&&opts.method!=="GET")headers.set("X-CSRF-Token",csrf);
 const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),30000);
 try{const res=await fetch("/api/mini/"+path,{...opts,headers,cache:"no-store",credentials:"omit",signal:controller.signal});if(!res.ok)throw Error("request");if(opts.blob)return await res.blob();if(res.status===204)return null;return await res.json();}finally{clearTimeout(timeout);}
}
const post=(path,data)=>api(path,{method:"POST",body:new URLSearchParams(data)});
const jsonPost=(path,data)=>api(path,{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(data)});
function closeMiniDialog(){if($("dialog").open)$("dialog").close();}
$("close").onclick=closeMiniDialog;
$("dialog").addEventListener("close",()=>{if($("dialog").open)return;urls.forEach(URL.revokeObjectURL);urls=[];$("dialog-body").replaceChildren();});
function dialog(title,...nodes){$("dialog-title").textContent=title;$("close").setAttribute("aria-label",t("close"));$("dialog-body").replaceChildren(...nodes);if(!$("dialog").open)$("dialog").showModal();}
function formDialog(title,nodes,label,action){
 const f=add(el("form",null,"stack"),...nodes),submit=el("button",label,"primary");submit.type="submit";f.append(submit);
 f.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;try{await action();}catch(_){toast(t("error"));}finally{submit.disabled=false;}};
 dialog(title,f);
}
async function imageDialog(path,title){const blob=await api(path,{blob:true}),url=URL.createObjectURL(blob);const img=el("img",null,"qr");img.alt=title;img.src=url;dialog(title,img);urls.push(url);}

async function copySecret(value){
 if(navigator.clipboard && navigator.clipboard.writeText){try{await navigator.clipboard.writeText(value);toast(t("copied"));return;}catch(_){}}
 const box=el("textarea");box.value=value;box.setAttribute("readonly","");document.body.append(box);box.select();
 const ok=document.execCommand("copy");box.remove();if(!ok)throw Error("copy");toast(t("copied"));
}

Object.assign(labels.my,{quickBuy:"ဝယ်ရန်",quickTopup:"ငွေဖြည့်",quickRedeem:"ကုဒ်သုံးရန်",quickSupport:"အကူအညီ"});

/* Keep the dialog within the visible area when a mobile keyboard opens. */
if(window.visualViewport){
 const resizeDialog=()=>document.documentElement.style.setProperty('--visible-height',window.visualViewport.height+'px');
 window.visualViewport.addEventListener('resize',resizeDialog);resizeDialog();
}

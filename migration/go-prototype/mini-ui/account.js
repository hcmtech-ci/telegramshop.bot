"use strict";
function customerStatusDialog(title,status,reference,amount){
 const complete=status==="completed"||status==="approved";
 const panel=card(el("span",t(complete?"success":status||"unavailable"),"badge "+(complete?"good":"warn")));
 const grid=el("div",null,"customer-fact-grid");
 if(reference)grid.append(customerFact(t("id"),"#"+reference,"plans","blue"));
 if(amount!=null)grid.append(customerFact(t("amount"),money(amount),"wallet","green"));
 if(grid.childElementCount)panel.append(grid);
 const actions=add(el("div",null,"customer-action-grid"),customerAction("closeIcon",t("close"),closeMiniDialog,"blue"),customerAction("keys",t("keys"),()=>{closeMiniDialog();return navigate("keys");},"teal"));
 dialog(title,panel,actions);
}
async function wallet(){
 const [balance,history,topups]=await Promise.all([api("wallet"),api("wallet-history"),api("topups")]);
 const ledger=card();if(!history.length)ledger.append(el("p",t("empty")));
 history.forEach(x=>ledger.append(row(el("span",money(x.delta_mmk)),el("small",date(x.at)))));
 const tops=card();if(!topups.length)tops.append(el("p",t("empty")));
 topups.forEach(x=>tops.append(row(el("span",money(x.amount_mmk)),el("span",t(x.status),"badge"),el("small",date(x.at)))));
 return [heading("wallet"),walletHero(balance.balance_mmk,add(el("div",null,"wallet-page-actions"),btn(t("topup"),topupDialog,"primary"))),section(t("topup"),tops),section(t("history"),ledger)];
}
async function topupDialog(){
 const accounts=await api("payment-accounts");if(!accounts.length){dialog(t("topup"),el("p",t("unavailable")));return;}
 const account=select(accounts.map(a=>[String(a.id),a.name]),String(accounts[0].id)),info=el("div",null,"stack");
 const amount=input("number",{min:1000,max:1000000000,required:true}),file=input("file",{accept:"image/png,image/jpeg",required:true});
 let qrGeneration=0;
 function update(){
  const a=accounts.find(x=>String(x.id)===account.value),generation=++qrGeneration;
  info.replaceChildren(el("p",a.number),el("small",a.instructions));
  if(a.has_qr){const img=el("img",null,"qr");img.alt=a.name;info.append(img);
   api("payment-accounts/"+a.id+"/qr",{blob:true}).then(blob=>{
    if(generation!==qrGeneration)return;
    const url=URL.createObjectURL(blob);img.onload=img.onerror=()=>URL.revokeObjectURL(url);img.src=url;
   }).catch(()=>img.replaceWith(el("small",t("unavailable"))));
  }
 }
 account.onchange=update;update();const key=nonce();
 formDialog(t("topup"),[field(t("accounts"),account),info,field(t("amount"),amount),field(t("proof"),file)],t("submit"),async()=>{
  const data=new FormData();data.set("account_id",account.value);data.set("amount_mmk",amount.value);data.set("idempotency_key",key);data.set("image",file.files[0]);
  const result=await api("topups",{method:"POST",body:data});customerStatusDialog(t("topup"),result.status,result.id,amount.value);
 });
}
function redeemDialog(){
 const code=input("text",{required:true,placeholder:"FREE-…",maxLength:20});
 formDialog(t("redeem"),[field(t("redeem"),code)],t("confirm"),async()=>{const result=await post("redeem",{code:code.value.trim()});customerStatusDialog(t("redeem"),result.status);});
}
async function supportDialog(){
 const messages=await api("support"),log=el("div",null,"support-log");
 if(!messages.length)log.append(el("p",t("empty")));
 messages.slice().reverse().forEach(m=>{
  const n=card(row(el("small",date(m.at)),el("span",t(m.delivery),"badge")),el("p",m.body));
  n.classList.add("support-message");n.dataset.direction=m.direction||"unknown";
  if(m.attachment)n.append(btn(t("open"),()=>imageDialog("support/"+m.id+"/image",t("support"))));log.append(n);
 });
 const body=el("textarea"),file=input("file",{accept:"image/png,image/jpeg"}),key=nonce(),f=add(el("form",null,"stack"),field(t("message"),body),field(t("attachment"),file));
 const send=el("button",t("send"),"primary");send.type="submit";f.append(send);
 f.onsubmit=async e=>{e.preventDefault();if(send.disabled)return;send.disabled=true;
  try{const data=new FormData();data.set("body",body.value);data.set("idempotency_key",key);if(file.files[0])data.set("image",file.files[0]);await api("support",{method:"POST",body:data});toast(t("success"));closeMiniDialog();await supportDialog();}
  catch(_){toast(t("error"));}finally{send.disabled=false;}
 };
 dialog(t("support"),log,f);
}
async function profile(){
 const header=card(row(navIcon("profile"),add(el("div",null,"profile-identity"),el("h2",session.name),el("small",t("id")+": "+session.telegram_id))));
 const settings=el("section",null,"profile-settings");
 for(const [icon,label,fn] of [["profile","appearance",settingsDialog],["support","support",supportDialog],["redeem","redeem",redeemDialog]]){
  const b=btn("",fn,"profile-setting-row");add(b,navIcon(icon),el("span",t(label)),el("span","›","profile-chevron"));settings.append(b);
 }
 return [heading("profile"),header,settings];
}
function settingsDialog(){
 let selected=preset;
 const design=el("fieldset",null,"preset-options"),legend=el("legend",t("design"));design.append(legend);
 for(const k of ["pearl","aurora","indigo"]){
  const choice=el("label",null,"preset-choice"),radio=input("radio",{name:"preset",value:k,checked:k===preset});
  const sample=el("span",null,"preset-sample");sample.dataset.preset=k;sample.setAttribute("aria-hidden","true");
  add(choice,radio,sample,el("span",t(k)));design.append(choice);radio.onchange=()=>{if(radio.checked)selected=k};
 }
 const l=select([["my","မြန်မာ"],["en","English"]],lang),th=select(["system","light","dark"].map(k=>[k,t(k)]),theme);
 formDialog(t("appearance"),[design,field(t("language"),l),field(t("theme"),th)],t("confirm"),async()=>{
  preset=selected;lang=l.value;theme=th.value;try{localStorage.setItem("hcm-mini-preset",preset);localStorage.setItem("hcm-mini-language",lang);localStorage.setItem("hcm-mini-theme",theme);}catch(_){}
  appearance();closeMiniDialog();await navigate(page);
 });
}
$("appearance").onclick=settingsDialog;
async function start(){
 appearance();nav();
 if(!init){$("main").replaceChildren(card(el("p",t("auth"))));return;}
 try{session=await api("session");csrf=session.csrf_token;$("identity").textContent=session.name;await navigate("home");}
 catch(_){$("main").replaceChildren(card(el("p",t("auth")),btn(t("retry"),start)));}
}
run(start);

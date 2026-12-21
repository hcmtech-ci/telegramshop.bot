import {resultCredentials,resultQR,resultMetric} from './result-credentials.js';
import {element as el} from './components.js';
import {button} from './buttons.js';

const enabled=v=>v===true||v===1||v==='1'||v==='true';
const quotaLabel=q=>enabled(q.unlimited_data)?'Unlimited data':q.quota_gb+' GB';
const validityLabel=q=>enabled(q.unlimited_validity)?'Unlimited validity':(q.validity_days??q.days)+' days';
export function issuanceMoney(value){
 try{if(value==null||value==='')return 'Unavailable';return new Intl.NumberFormat().format(BigInt(value))+' MMK'}catch{return 'Unavailable'}
}
export function walletAfter(balance,charge){
 try{if(balance==null||charge==null)return null;const b=BigInt(balance),c=BigInt(charge);return c>=0n&&b>=c?(b-c).toString():null}catch{return null}
}
export function issuanceState(status){
 return ({completed:['Issuance completed','success'],failed:['Issuance failed','error'],refunded:['Issuance refunded','warning'],unknown:['Reconciliation required','warning'],working:['Processing','neutral'],reserved:['Pending','neutral']})[status]||['Reconciliation required','warning'];
}
const field=(label,input)=>{const l=el('label',label,'key-field');l.append(input);return l};
const input=(value='',type='text')=>{const i=el('input');i.type=type;i.value=String(value??'');return i};
const btn=(label,fn,variant='secondary')=>{const b=button(label,{variant});b.onclick=fn;return b};
const fact=(name,value)=>{const row=el('div','','key-fact');row.append(el('span',name),el('strong',String(value??'Unavailable')));return row};
const facts=rows=>{const f=el('div','','key-facts');for(const r of rows)f.append(fact(...r));return f};
const grid=(...children)=>{const g=el('div','','key-grid');g.append(...children);return g};
export function keyWorkflowShell(open,title){
 const {d,content}=open(title);d.classList.remove('drawer','vpn-drawer','shop-drawer');d.classList.add('key-workflow');
 const close=d.lastElementChild;close.classList.add('key-close');close.textContent='×';close.setAttribute('aria-label','Close '+title);
 const body=el('div','','key-body'),footer=el('div','','key-footer');content.classList.add('key-content');content.replaceChildren(body,footer);
 return {d,body,footer,title:d.querySelector('h2')};
}
export function openKeyIssuance({open,get,post,verify,permissions,customer,csrf:uiCsrf,onComplete}){
 const ui=keyWorkflowShell(open,'Issue key'),{d,body,footer}=ui;
 let selected=customer||null,mode='free',group='',plan='',custom=false,groups=[],plans=[],capacities=new Map(),manual=false,searchSeq=0,searchTimer,nonce='',lastPayload='',quote=null,submitted=false,closed=false;
 let values={plan_name:'',quota_gb:'',validity_days:'',device_limit:'1',price_mmk:'0'};
 const error=el('p','','key-error');error.setAttribute('role','alert');
 const close=()=>{if(!submitted||quote?.finished)d.close()};
 d.querySelector('.key-close').onclick=close;
 d.addEventListener('cancel',e=>{if(submitted&&!quote?.finished)e.preventDefault()});
 d.addEventListener('close',()=>{closed=true;clearTimeout(searchTimer);searchSeq++},{once:true});
 const canSearch=permissions.customers===true,canWallet=permissions.wallet===true;
 function heading(title,step){ui.title.textContent=title;body.replaceChildren();footer.replaceChildren();
  const steps=el('div','','key-steps');for(const [i,s] of ['Configure','Review','Result'].entries()){const item=el('span',s,i===step?'current':'');if(i===step)item.setAttribute('aria-current','step');steps.append(item)}body.append(steps)}
 function actions(left,right){footer.replaceChildren(left,right)}
 function capture(){
  for(const i of body.querySelectorAll('[data-key-field]'))values[i.dataset.keyField]=i.value;
 }
 function chooseCustomer(c){selected=c;manual=false;render()}
 function customerSection(){
  const box=el('section','','key-section');box.append(el('h3','Customer'));
  if(manual){
   const id=input(selected?.id||'','text'),name=input(selected?.name||''),user=input(selected?.username||'');
   id.inputMode='numeric';id.required=name.required=true;
   const verified=input('','checkbox');verified.checked=false;
   const save=btn('Use Telegram details',()=>{
    if(!/^[1-9]\d{0,14}$/.test(id.value.trim())||!name.value.trim()||!verified.checked){error.textContent='Enter a valid Telegram ID and name, and confirm verification.';return}
    capture();chooseCustomer({id:id.value.trim(),name:name.value.trim(),username:user.value.trim()});
   },'primary');
   box.append(field('Telegram ID',id),field('Name',name),field('Username (optional)',user),field('I verified these Telegram details',verified),save,btn('Back to search',()=>{capture();manual=false;render()}));return box;
  }
  if(selected){const row=el('div','','key-selection');row.append(el('strong',selected.name||'Unnamed customer'),el('small','Telegram ID · '+selected.id),btn('Change',()=>{capture();selected=null;render()}));box.append(row)}
  else if(canSearch){
   const search=input('','search'),results=el('div','','key-search-results');search.placeholder='Telegram ID, name or username';box.append(field('Search customer',search),results);
   search.oninput=()=>{clearTimeout(searchTimer);const seq=++searchSeq;results.replaceChildren();if(!search.value.trim())return;
    searchTimer=setTimeout(async()=>{try{const data=await get('/api/console/shop/customers?'+new URLSearchParams({search:search.value.trim(),limit:10}));if(seq!==searchSeq||closed||!results.isConnected)return;
     if(!data.items?.length)results.append(el('small','No matching customers'));
     for(const c of data.items||[])results.append(btn((c.name||'Unnamed')+' · '+c.id,()=>{capture();chooseCustomer(c)},'ghost'));
    }catch{if(seq===searchSeq)results.textContent='Customer search unavailable.'}},250)};
  }
  if(!selected)box.append(btn('Add by Telegram ID',()=>{capture();manual=true;render()},'ghost'));
  return box;
 }
 function render(){
  heading('Issue key',0);body.append(customerSection());
  const modes=el('div','','key-grid');for(const [v,label] of [['free','Free key'],['wallet','Wallet charged']]){
   const b=btn(label,()=>{capture();mode=v;render()},'toggle');b.setAttribute('aria-pressed',String(mode===v));modes.append(b)}
  body.append(el('h3','Issuance type'),modes,el('h3','Server group'));
  const groupGrid=el('div','','key-grid');for(const g of groups){
   const cap=capacities.get(String(g.id)),fresh=cap?.fresh===true&&Number.isSafeInteger(cap.available_capacity);
   const b=btn('',()=>{capture();group=String(g.id);plan='';custom=false;loadPlans()},'toggle');b.classList.add('key-group');
   b.setAttribute('aria-pressed',String(group===String(g.id)));b.disabled=!fresh||cap.available_capacity<=0||g.status!=='active';
   b.append(el('strong',g.name),el('small',fresh?cap.available_capacity+' available':'Capacity unavailable'));groupGrid.append(b)
  }body.append(groupGrid,el('small','Server and inbound are allocated automatically within the selected group.'));
  const select=el('select');const placeholder=el('option','Select a plan');placeholder.value='';select.append(placeholder);
  for(const p of plans){const o=el('option',p.name+' · '+quotaLabel(p)+' / '+validityLabel(p));o.value=String(p.id);select.append(o)}
  if(permissions.keys){const o=el('option','Custom terms');o.value='custom';select.append(o)}
  select.value=custom?'custom':plan;select.onchange=()=>{plan=select.value;custom=plan==='custom';if(custom){values.unlimited_data=false;values.unlimited_validity=false}if(!custom){const p=plans.find(p=>String(p.id)===plan);if(p)values={plan_name:p.name,quota_gb:p.quota_gb,validity_days:p.validity_days,device_limit:p.device_limit,price_mmk:p.price_mmk,unlimited_data:p.unlimited_data,unlimited_validity:p.unlimited_validity}}render()};
  body.append(field('Plan',select));
  if(custom){
   for(const [key,label,type] of [['plan_name','Plan name','text'],['quota_gb','Quota (GB)','number'],['validity_days','Validity (days)','number'],['device_limit','Device limit','number'],['price_mmk','Price (MMK)','number']]){
    const i=input(values[key],type);i.dataset.keyField=key;if(type==='number'){i.min=key==='price_mmk'?'0':'1';i.step=key==='quota_gb'?'any':'1'}body.append(field(label,i))
   }
  }else if(plan)body.append(facts([['Quota',quotaLabel(values)],['Validity',validityLabel(values)],['Devices',values.device_limit],['Price',issuanceMoney(values.price_mmk)]]));
  if(mode==='wallet'){body.append(fact('Wallet balance',canWallet?issuanceMoney(selected?.balance_mmk):'Permission required'));if(plan&&walletAfter(selected?.balance_mmk,values.price_mmk)==null)body.append(el('p','Insufficient or unavailable wallet balance.','key-error'))}
  body.append(error);const review=btn('Review',reviewQuote,'primary');actions(btn('Cancel',close),review);
 }
 async function loadPlans(){
  plans=[];render();if(!group)return;const target=group;
  try{const data=await get('/api/console/shop/plans?limit=100');if(closed||target!==group)return;
   plans=(data.items||[]).filter(p=>String(p.group_id)===target&&Number(p.active)===1);render();
  }catch{error.textContent='Plan list unavailable. Custom terms require authorization.'}
 }
 async function reviewQuote(){
  capture();error.textContent='';
  if(!selected||!group||!plan||!values.plan_name||!Number(values.quota_gb)||Number(values.validity_days)<1||Number(values.device_limit)<1||Number(values.price_mmk)<0){error.textContent='Select a customer, available group and valid plan terms.';return}
  if(mode==='wallet'&&(!canWallet||walletAfter(selected.balance_mmk,values.price_mmk)==null)){error.textContent='Wallet balance is insufficient or unavailable.';return}
  const payload={user_id:String(selected.id),name:selected.name||'',username:selected.username||'',group_id:group,plan_id:'0',...values,charge_mode:mode,...(!custom?{group_plan_id:plan}:{})};
  const fingerprint=JSON.stringify(payload);if(fingerprint!==lastPayload){nonce=crypto.randomUUID();lastPayload=fingerprint;quote=null}
  const review=footer.lastElementChild;review.disabled=true;
  try{if(!await verify())return;const result=await post('/api/finance/manual-issues/preview',{...payload,nonce});if(closed)return;quote=result;renderReview()}
  catch(e){error.textContent=e.status===409?'Balance or operation changed. Refresh and review again.':'Preview unavailable. No issuance was confirmed.'}
  finally{review.disabled=false}
 }
 function renderReview(){
  heading('Review issuance',1);const q=quote.quote;const g=groups.find(x=>String(x.id)===String(q.group_id));
  body.append(facts([['Customer',q.name],['Telegram ID',q.user_id],['Server group',g?.name||'Unavailable'],['Quota',quotaLabel(q)],['Validity',validityLabel(q)],['Devices',q.devices],['Charge',issuanceMoney(q.amount_mmk)]]));
  if(mode==='wallet')body.append(el('h3','Wallet transaction'),facts([['Before',issuanceMoney(selected.balance_mmk)],['Charge',issuanceMoney(q.amount_mmk)],['After',issuanceMoney(walletAfter(selected.balance_mmk,q.amount_mmk))]]));
  body.append(el('p','Balance and capacity are checked again on confirmation.','key-note'),error);
  actions(btn('Back',()=>{error.textContent='';render()}),btn('Confirm issue',confirm,'primary'));
 }
 async function confirm(){
  if(submitted)return;submitted=true;footer.querySelectorAll('button').forEach(b=>b.disabled=true);
  try{if(!await verify()){submitted=false;return}const result=await post('/api/finance/manual-issues/'+quote.issue_id+'/confirm',{});
   quote.finished=true;renderResult(result.status,result.order_id,result);onComplete?.();
  }catch{quote.finished=true;renderResult('unknown',null);onComplete?.()}
  finally{submitted=false;if(!quote?.finished)footer.querySelectorAll('button').forEach(b=>b.disabled=false)}
 }
 function renderResult(status,order,result={}){

  heading(status==='completed'?'VPN key created':'Issuance result',2);body.replaceChildren();
  d.classList.add('key-result-mode');d.dataset.resultState=status;const [label,tone]=issuanceState(status);
  const badge=el('strong',label,'key-result');badge.dataset.tone=tone;
  if(status==='completed'){ui.title.textContent='VPN key created';body.append(el('p',order?'Order #'+order+' · Issuance completed':'Issuance completed','key-order-reference'))}
  else body.append(badge,el('p',order?'Order #'+order:'Order reference unavailable','key-note'));
  const identity=el('div','','key-result-identity');
  identity.append(resultMetric('Customer ID',selected?.id||'Unavailable','profile','blue'),resultMetric('Server group',groups.find(g=>String(g.id)===group)?.name||'Unavailable','groups','teal'),resultMetric('Plan',quote.quote.plan||'Unavailable','layers','purple'));
  if(status==='completed'&&result.panel_id&&result.inbound_id)identity.append(resultMetric('Panel · Inbound','#'+result.panel_id+' · #'+result.inbound_id,'panels','blue'));
  body.append(identity);
  const metrics=el('div','','key-result-metrics');
  for(const [name,value,icon,tone] of [['Quota',quotaLabel(quote.quote),'storage','blue'],['Validity',validityLabel(quote.quote),'clock','teal'],['Devices',quote.quote.devices+' device'+(Number(quote.quote.devices)===1?'':'s'),'clients','purple'],['Wallet charge',issuanceMoney(quote.quote.amount_mmk),'wallet','green']]){
   metrics.append(resultMetric(name,value,icon,tone))
  }body.append(metrics);
  if(status==='completed'){
   const path='/api/finance/manual-issues/'+quote.issue_id+'/credential';
   body.append(resultCredentials({load:(kind,format)=>post(path,{kind,format}),verify,allowed:permissions.customers&&permissions.keys,qr:async(kind,label,focus)=>{
    const response=await fetch(path,{method:'POST',body:new URLSearchParams({kind,format:'qr',csrf:uiCsrf}),credentials:'same-origin',cache:'no-store',redirect:'error',signal:AbortSignal.timeout(15000)});
    if(!response.ok)throw Error('Unavailable');
    const source=await new Promise((resolve,reject)=>{const reader=new FileReader();reader.onload=()=>resolve(reader.result);reader.onerror=reject;response.blob().then(blob=>reader.readAsDataURL(blob),reject)});
    resultQR(label,source,focus);
   }}));
  }
  if(status!=='completed')body.append(el('p','Check Operations Center before attempting another issuance.','key-note'));
  if(order&&permissions.keys&&permissions.renewals&&permissions.customers){
   const link=el('a','View operation','key-operation-link');link.href='#operations';
   link.onclick=async e=>{e.preventDefault();const {queueOperation}=await import('./operations.js');queueOperation('manual',Number(order));d.close();location.hash='operations'};footer.append(link);
  }
  footer.append(btn('Close',()=>d.close(),'secondary'));
 }
 heading('Issue key',0);body.append(el('p','Loading verified groups…'));footer.append(btn('Cancel',close));
 (async()=>{try{
  const data=await get('/api/console/shop/groups?limit=100');if(closed)return;groups=(data.items||[]).filter(g=>g.status==='active');
  if(permissions.panels)await Promise.all(groups.map(async g=>{try{const c=await get('/api/server-groups/'+g.id+'/allocation-capacity');if(String(c.group_id)===String(g.id))capacities.set(String(g.id),c)}catch{}}));
  if(!closed)render();
 }catch{if(!closed){body.replaceChildren(el('p','Server groups unavailable.'));footer.replaceChildren(btn('Close',close))}}})();
 return d;
}


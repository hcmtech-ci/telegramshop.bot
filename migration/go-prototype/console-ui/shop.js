import {openKeyIssuance,keyWorkflowShell} from './key-issuance.js';
import {cardSurface,cardHeader,cardBody,cardFooter,cardMetadata,cardStatus,CompactRecord,CompactFacts,CompactMetricGrid,recordHeaderIcon,recordTiles,recordActionGrid,recordQuickAction} from './compact-card.js';

import {request} from './api.js';

import {element as el,confirmDialog,stateCard} from './components.js';

import {button} from './buttons.js';
import {presentVerification} from './security-dialog.js';
import {iconNode} from './icons.js';
import {resultMetric} from './result-credentials.js';
import {imagePreview} from './image-preview.js';
import {detailTile,detailGrid,financialTone,signedMoney} from './detail-tiles.js';

import {PageToolbar,ViewSwitcher,CompactActionBar,FilterToolbar,OverflowMenu,ManagementButton} from './management-ui.js';



const fields={customers:['name','username','balance_mmk','key_count','status'],plans:['name','group_name','quota_gb','validity_days','price_mmk','device_limit','active'],orders:['id','customer_name','group_name','plan','amount_mmk','status','created'],renewals:['id','customer_name','plan','amount_mmk','duration_days','status','created_at'],redeem:['id','group_name','plan','duration_days','use_count','usage_limit','active','expires_at','created'],wallet:['id','name','balance_mmk'],transactions:['id','customer_name','delta_mmk','reason','created'],topups:['id','customer_name','amount_mmk','status','created'],accounts:['name','account_number','instructions','active']};

const labels={id:'ID',name:'Name',username:'Username',balance_mmk:'Wallet',key_count:'Keys',group_name:'Server group',quota_gb:'Quota GB',validity_days:'Days',price_mmk:'Price',device_limit:'Devices',active:'Active',customer_name:'Customer',plan:'Plan',amount_mmk:'Amount',status:'Status',created:'Created',created_at:'Created',expires_at:'Code expiry',duration_days:'Days',use_count:'Used',usage_limit:'Limit',delta_mmk:'Change',reason:'Reason',account_number:'Account number',instructions:'Instructions'};

const money=n=>{if(n==null||String(n).trim()==='')return 'Unavailable';try{return new Intl.NumberFormat().format(BigInt(String(n)))+' MMK'}catch{return 'Unavailable'}};

const value=(key,v)=>key==='expires_at'&&v===''?'No expiry':v==null||v===''?'Unavailable':key.endsWith('_mmk')?money(v):key==='active'?(v?'Active':'Inactive'):['created','created_at','reviewed_at'].includes(key)?recordDate(v):String(v);

// Financial records keep their real identifiers for actions and use names for display.
const recordPages=new Set(['orders','renewals','topups','transactions','wallet']);
const recordAmount={orders:'amount_mmk',renewals:'amount_mmk',topups:'amount_mmk',transactions:'delta_mmk',wallet:'balance_mmk'};
const recordName=(page,item)=>String((page==='wallet'?item.name:item.customer_name)||'').trim()||'Customer name unavailable';
const recordDate=v=>{
 if(!v)return 'Unavailable';
 const text=String(v),plain=/^(\d{4}-\d{2}-\d{2})(?:[ T](\d{2}:\d{2}))?(?::\d{2}(?:\.\d+)?)?$/.exec(text);
 if(plain)return plain[1]+(plain[2]?' '+plain[2]:'');
 const date=new Date(text);
 return Number.isNaN(date.getTime())?'Unavailable':date.toISOString().slice(0,16).replace('T',' ')+' UTC';
};
const recordTone=state=>['completed','approved','active'].includes(state)?'success':['failed','rejected','blocked'].includes(state)?'error':['pending','reserved','recovery','uncertain'].includes(state)?'warning':'neutral';
const recordMoney=(page,item)=>{
 const n=item[recordAmount[page]],formatted=money(n);
 return page==='transactions'&&formatted!=='Unavailable'&&BigInt(String(n))>0n?'+'+formatted:formatted;
};
const label=(name,input)=>{const l=el('label',name);l.append(input);return l};

const btn=(name,fn,variant='outline')=>{const b=button(name,{variant});b.onclick=fn;return b};

export function mountShop(root,page,session,head){

 let offset=0,search='',status='',from='',to='',kind='',view='cards',controller,disposed=false,dialogs=new Set();

 const get=(path,signal)=>request(path,{signal});

 const post=(path,data,method='POST')=>request(path,{method,body:data,csrf:session.csrf,timeout:45000});

 const statusLine=el('p','','vpn-status');statusLine.setAttribute('role','status');

 const body=el('div','','shop-body');root.append(body);

 const can=p=>session.permissions[p]===true;

 async function copyRedeemCode(item,feedback=statusLine){
  if(!can('keys')||typeof item.id!=='string'||!item.id)return;
  try{await navigator.clipboard.writeText(item.id);feedback.textContent='Code copied.'}
  catch{feedback.textContent='Copy unavailable. Check browser clipboard permission.'}
 }
 const manageRedeem=(item,action,extra={})=>post('/api/console/redeem-codes/manage',{code:item.id,action,...extra});
 function editRedeem(item){
  form('Edit code expiry',[['expires_at','Code expiry (RFC3339, blank for no expiry)','text',item.expires_at]],data=>manageRedeem(item,'edit',data),
   {sensitive:true,description:'Only unused codes can be edited. Key terms and single-use rules remain unchanged.'});
 }
 function changeRedeem(item,action){
  const title=action==='delete'?'Delete code':action==='enable'?'Enable code':'Disable code';
  const description=action==='delete'?'Permanently delete this unused code? Existing keys and redemption history are preserved.':
   action==='disable'?'Prevent further redemption. Previously issued keys remain unchanged.':'Allow this unused code to be redeemed again.';
  form(title,[],()=>manageRedeem(item,action,action==='delete'?{confirm:'DELETE'}:{}),{sensitive:true,description});
 }
 async function redeemHistory(item){
  const {d,content}=dialog('Redemption history');
  if(!await verify()){d.close();return}
  const list=el('div','','shop-detail-list'),more=btn('Load older events',()=>loadPage());content.append(list,more);
  let before=0;
  async function loadPage(){
   more.disabled=true;
   try{
    const data=await manageRedeem(item,'history',before?{before:String(before)}:{});
    for(const event of data.events||[])list.append(el('p',event.action+' · '+recordDate(event.created_at)));
    if(!list.childNodes.length)list.append(el('p','No redemption events recorded.'));
    before=data.next||0;more.hidden=!before;
   }catch{list.append(el('p','History unavailable. Verify your session and retry.'));more.hidden=true}
   finally{more.disabled=false}
  }
  await loadPage();
 }
 const redeemActions=item=>can('keys')?[
  {label:'View details',onClick:()=>detail(item)},
  {label:'Copy code',onClick:()=>copyRedeemCode(item)},
  ...(Number(item.can_delete)===1?[{label:'Edit',onClick:()=>editRedeem(item)}]:[]),
  ...(Number(item.active)===1?[{label:'Disable',onClick:()=>changeRedeem(item,'disable')}]:
   Number(item.can_delete)===1&&(!item.expires_at||Date.parse(item.expires_at)>Date.now())?[{label:'Enable',onClick:()=>changeRedeem(item,'enable')}]:[]),
  {label:'Redemption history',onClick:()=>redeemHistory(item)},
  ...(Number(item.can_delete)===1?[{label:'Delete',danger:true,onClick:()=>changeRedeem(item,'delete')}]:[])
 ]:[];
 function deletePlan(item){
  form('Delete plan',[],()=>post('/api/groups/'+item.group_id+'/plans/'+item.id,{confirm:'true'},'DELETE'),
   {sensitive:true,description:'Delete only if no historical records reference this plan.'});
 }
 function deleteAccount(item){
  form('Delete account',[],()=>post('/api/console/payment-accounts/'+item.id,{action:'delete',confirm:'true'}),
   {sensitive:true,description:'Accounts with existing top-up records cannot be deleted.'});
 }
 function managementActions(item){
  if(page==='redeem')return redeemActions(item);
  if(page==='plans'&&can('plans'))return [
   {label:'View details',onClick:()=>detail(item)},{label:'Edit',onClick:()=>planForm(item)},
   {label:'Delete',danger:true,onClick:()=>deletePlan(item)}];
  if(page==='accounts'&&can('payments'))return [
   {label:'View details',onClick:()=>detail(item)},{label:'Edit',onClick:()=>accountForm(item)},
   {label:'Delete',danger:true,onClick:()=>deleteAccount(item)}];
  return [];
 }
 function redeemCard(item){
  const card=cardSurface(el('article','','shop-card redeem-card')),head=cardHeader();
  const title=el('strong',String(item.id||'Unavailable'),'redeem-code-name');
  head.append(iconNode('redeem'),title,cardStatus(item.active?'Active':'Inactive',item.active?'success':'neutral'));
  card.append(head);
  const tiles=el('div','','redeem-tiles');
  const facts=[['panels','Server group',value('group_name',item.group_name)],
   ['layers','Plan',value('plan',item.plan)],['clock','Validity',item.duration_days>0?item.duration_days+' days':'Unavailable'],
   ['clock','Code expiry',value('expires_at',item.expires_at)]];
  for(const [icon,label,text] of facts){
   const tile=el('div','','redeem-tile'),copy=el('div','','redeem-tile-copy');
   copy.append(el('span',label),el('strong',text));tile.append(iconNode(icon),copy);tiles.append(tile);
  }
  card.append(tiles);
  const usage=el('div','','redeem-usage'),used=Number(item.use_count),limit=Number(item.usage_limit);
  const valid=item.use_count!=null&&item.usage_limit!=null&&Number.isFinite(used)&&Number.isFinite(limit)&&used>=0&&limit>0;
  usage.append(el('span',valid?'Used '+used+' / '+limit:'Usage unavailable'));
  if(valid){
   const bar=el('progress');bar.max=limit;bar.value=Math.min(used,limit);
   bar.setAttribute('aria-label','Redemption usage');usage.append(bar);
  }
  card.append(usage,el('p','Created '+recordDate(item.created),'redeem-created'));
  const actions=redeemActions(item),footer=cardFooter();footer.classList.add('redeem-footer');
  if(actions.length)footer.append(recordActionGrid(OverflowMenu('Redeem code actions',actions)));
  if(footer.childNodes.length)card.append(footer);
  return card;
 }

 const primary=page==='customers'&&can('keys')?{label:'Issue key',onClick:()=>issue(null)}:page==='plans'?{label:'Add plan',onClick:()=>planForm()}:page==='accounts'?{label:'Add account',onClick:()=>accountForm()}:page==='redeem'?{label:'Create redeem codes',onClick:()=>redeemForm()}:null;

 const toolbar=PageToolbar(head,{onRefresh:load,primary});

 function dialog(title){

  const d=el('dialog','','drawer vpn-drawer shop-drawer'),h=el('h2',title),content=el('div','','vpn-drawer-content');

  h.id='shop-dialog-'+crypto.randomUUID();d.setAttribute('aria-labelledby',h.id);d.append(h,content,btn('Close',()=>d.close()));document.body.append(d);dialogs.add(d);

  d.addEventListener('close',()=>{dialogs.delete(d);d.remove()},{once:true});d.showModal();return {d,content};

 }

 async function verify(){

  return new Promise(resolve=>{

   const {d,content}=dialog('Verify your session'),form=el('form','','vpn-form'),password=el('input'),factor=el('input'),error=el('p','','vpn-form-error');

   password.type='password';password.autocomplete='current-password';password.required=true;factor.autocomplete='one-time-code';

   const submit=button('Verify',{variant:'primary'});submit.type='submit';form.append(label('Password',password),label('Authenticator or recovery code if enabled',factor),error,submit);content.append(form);presentVerification(d,form,error,submit);

   let verified=false;d.addEventListener('close',()=>{password.value='';factor.value='';resolve(verified)},{once:true});

   form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;submit.disabled=true;

    try{await post('/api/security/reauthenticate',{password:password.value,factor:factor.value});session.csrf=(await get('/api/console/session')).csrf;verified=true;d.close()}

    catch{error.textContent='Verification failed';password.value='';factor.value=''}finally{submit.disabled=false}};

  });

 }

 function form(title,defs,save,{sensitive=false,description=''}={}){

  const {d,content}=dialog(title),f=el('form','','vpn-form'),inputs={},error=el('p','','vpn-form-error');error.setAttribute('role','alert');

  if(description)f.append(el('p',description));

  for(const [key,text,type='text',initial='',choices=null] of defs){

   const i=el(choices?'select':'input');if(choices){for(const [v,t] of choices){const o=el('option',t);o.value=v;i.append(o)}}else i.type=type;

   i.name=key;i.value=String(initial??'');if(type!=='file'&&!['username','instructions','expires_at'].includes(key))i.required=true;

   if(type==='file'){i.accept='image/png,image/jpeg';i.required=false}inputs[key]=i;
   if(type==='file'){f.append(el('span',text),imagePreview(i,{limits:'PNG or JPEG · Maximum 512 KB',fallback:'No image',shape:'qr'}))}
   else f.append(label(text,i));

  }

  if(inputs.unlimited_data&&inputs.quota_gb&&inputs.unlimited_validity&&inputs.validity_days){
  const sync=()=>{for(const [mode,value,fallback] of [['unlimited_data','quota_gb','1'],['unlimited_validity','validity_days','30']]){const on=inputs[mode].value==='true';if(on&&!inputs[value].value)inputs[value].value=fallback;inputs[value].disabled=on;inputs[value].required=!on}};
  inputs.unlimited_data.addEventListener('change',sync);inputs.unlimited_validity.addEventListener('change',sync);sync();
 }
 const submit=button('Review and save',{variant:'primary'});submit.type='submit';f.append(error,submit);content.append(f);

  f.onsubmit=async e=>{e.preventDefault();if(submit.disabled||!f.reportValidity())return;submit.disabled=true;error.textContent='';

   try{

    const data={};for(const [k,i] of Object.entries(inputs))if(i.type!=='file')data[k]=i.value;

    if(!await confirmDialog('Confirm '+title,description||'Apply these changes?'))return;

    if(sensitive&&!await verify())return;

    await save(data,inputs);d.close();statusLine.textContent='Saved';load();

   }catch(e){error.textContent=e.status===409?'Record changed or operation conflicts. Refresh before retrying.':'Request unavailable. Check the current state before retrying.'}finally{submit.disabled=false}

  };

 }

 async function groupChoices(){const data=await get('/api/console/shop/groups?limit=100');return data.items.map(g=>[g.id,g.name+' ('+g.country_code+')'])}


 async function redeemForm(){
  try{
   const data=await get('/api/console/shop/groups?limit=100');
   const groups=(data.items||[]).filter(g=>g.status==='active');
   if(!groups.length){statusLine.textContent='No active server groups';return}
   const {d,body,footer}=keyWorkflowShell(dialog,'Create redeem codes'),nonce=crypto.randomUUID();
   const group=el('select'),days=el('input'),devices=el('input'),error=el('p','','key-error');
   error.setAttribute('role','alert');days.type=devices.type='number';days.min=devices.min='1';days.max='3650';devices.max='10000';days.value='30';devices.value='1';
   for(const g of groups){const o=el('option',g.name+' · '+g.country_code);o.value=g.id;group.append(o)}
   body.append(label('Server group',group),label('Key validity (days)',days),label('Device limit',devices),
    el('p','5 single-use codes · No default code expiry','key-note'),
    el('p','Codes remain bound to this group. Capacity is checked at redemption.','key-note'),error);
   let busy=false;
   const create=btn('Review batch',async()=>{
    if(busy||!days.reportValidity()||!devices.reportValidity())return;
    busy=true;create.disabled=true;
    try{
     if(!await confirmDialog('Create five redeem codes','Create five single-use codes for the selected group?'))return;
     if(!await verify())return;
     const result=await post('/api/console/redeem-batches',{group_id:group.value,days:days.value,devices:devices.value,idempotency_key:nonce});
     d.classList.add('key-result-mode');d.dataset.resultState='completed';
     d.querySelector('h2').textContent='Redeem codes created';body.replaceChildren();
     const facts=el('div','','key-result-metrics');for(const [name,value,icon,tone] of [['Server group',groups.find(g=>String(g.id)===group.value)?.name||'Unavailable','groups','blue'],['Plan','FREE','layers','purple'],['Validity',days.value+' days','clock','teal'],['Usage limit',String(result.usage_limit),'storage','blue'],['Code expiry','No expiry','clock','amber']])facts.append(resultMetric(name,value,icon,tone));body.append(facts);
     const codes=Array.isArray(result.codes)?result.codes:[];
     if(codes.length>1){
      const feedback=el('span','','result-feedback');feedback.setAttribute('role','status');
      const all=btn('Copy all',async()=>{try{await navigator.clipboard.writeText(codes.join('\n'));all.replaceChildren(iconNode('check'),document.createTextNode('Copied'));feedback.textContent='All codes copied.'}catch{feedback.textContent='Copy failed. Check clipboard permission.'}});
      all.prepend(iconNode('copy'));all.dataset.tone='teal';body.append(all,feedback);
     }
     for(const code of codes){const row=el('div','','result-credential'),input=el('input');input.readOnly=true;input.value=code;input.setAttribute('aria-label','Redeem code');const message=el('span','','result-feedback');message.setAttribute('role','status');const copy=btn('Copy code',async()=>{try{await navigator.clipboard.writeText(code);copy.replaceChildren(iconNode('check'),document.createTextNode('Copied'));copy.dataset.copied='true';message.textContent='Code copied.'}catch{message.textContent='Copy failed. Check clipboard permission.'}});copy.prepend(iconNode('copy'));row.append(input,copy,message);body.append(row)}
     footer.replaceChildren(btn('Close',()=>d.close(),'secondary'));load();
    }catch{error.textContent='Creation unavailable. Check history before retrying.'}
    finally{busy=false;create.disabled=false}
   },'primary');
   footer.append(btn('Cancel',()=>d.close()),create);
  }catch{statusLine.textContent='Server groups unavailable'}
 }
 const quotaText=(n,unlimited=false)=>{
  try{const b=BigInt(n);if(b===0n&&unlimited)return 'Unlimited';return (Number(b)/1073741824).toLocaleString(undefined,{maximumFractionDigits:2})+' GB'}catch{return 'Unavailable'}
 };
 const expiryText=n=>n===0?'Unlimited':Number.isFinite(n)&&n>0?new Date(n).toLocaleString():'Unavailable';
 async function reviewRenewal(item){
  const {d,body,footer}=keyWorkflowShell(dialog,'Review renewal');
  let dataPolicy='add',timePolicy='add',ticket='',busy=false;
  const error=el('p','','key-error');error.setAttribute('role','alert');
  const result=el('div','','key-section');
  const choice=(title,options,current,change)=>{
   const group=el('div','','key-grid');
   for(const [value,label] of options){const b=btn(label,()=>{if(busy)return;change(value);ticket='';result.replaceChildren();paintChoices();footer.replaceChildren(btn('Cancel',()=>d.close()),preview)},'toggle');b.setAttribute('aria-pressed',String(current===value));group.append(b)}
   const section=el('section','','key-section');section.append(el('h3',title),group);return section;
  };
  const choices=el('div','','key-section');
  function paintChoices(){choices.replaceChildren(
   choice('Quota mode',[['add','Add plan quota'],['replace','Replace quota'],['keep','Keep']],dataPolicy,v=>dataPolicy=v),
   choice('Validity mode',[['add','Add days'],['replace','Reset validity'],['keep','Keep']],timePolicy,v=>timePolicy=v))}
  body.append(factsForRenewal(item),choices,el('small','Amounts and days come from the approved renewal plan.','key-note'),result,error);paintChoices();
  const preview=btn('Preview terms',async()=>{
   if(busy||dataPolicy==='keep'&&timePolicy==='keep'){error.textContent='Choose at least one change.';return}
   busy=true;preview.disabled=true;error.textContent='';ticket='';result.replaceChildren();
   try{
    if(!await verify())return;
    const p=await post('/api/console/renewals/'+item.id+'/preview',{data_policy:dataPolicy,time_policy:timePolicy});ticket=p.review_token;
    const details=el('div','','key-facts');
    for(const [k,v] of [['Current quota',quotaText(p.current_quota_bytes,true)],['Used',quotaText(p.used_bytes)],['Current expiry',expiryText(p.current_expiry_ms)],['New quota',quotaText(p.new_quota_bytes,true)],['New expiry',expiryText(p.new_expiry_ms)],['Charge',money(p.price_mmk)]]){
     const row=el('div','','key-fact');row.append(el('span',k),el('strong',v));details.append(row)
    }
    result.append(el('h3','Server-calculated terms'),details);
    footer.replaceChildren(btn('Back',()=>{ticket='';result.replaceChildren();footer.replaceChildren(btn('Cancel',()=>d.close()),preview)}),btn('Confirm renewal',async()=>{
     if(busy||!ticket)return;
     if(!await confirmDialog('Confirm renewal','Charge '+money(p.price_mmk)+' for these terms?'))return;
     busy=true;
     try{if(!await verify())return;await post('/api/console/renewals/'+item.id+'/approve',{review_token:ticket});ticket='';d.close();statusLine.textContent='Renewal submitted';load()}
     catch{ticket='';error.textContent='Terms changed or outcome unavailable. Check the operation before retrying.'}
     finally{busy=false}
    },'primary'));
   }catch{error.textContent='Preview unavailable. Check the plan and panel status.'}
   finally{busy=false;preview.disabled=false}
  },'primary');
  footer.append(btn('Cancel',()=>d.close()),preview);
  function factsForRenewal(r){const box=el('div','','key-facts');for(const [k,v] of [['Customer',r.customer_name||'Unavailable'],['Key reference',r.key_kind&&r.key_id?r.key_kind+' #'+r.key_id:'Unavailable'],['Plan',r.plan],['Plan validity',r.unlimited_validity?'Unlimited':r.duration_days+' days'],['Charge',money(r.amount_mmk)]]){
   const row=el('div','','key-fact');row.append(el('span',k),el('strong',String(v??'Unavailable')));box.append(row)}return box}
 }
 async function freeRenewal(k,customer){
  const {d,content}=dialog('Free renewal');
  d.classList.add('free-renewal-dialog');
  const close=d.lastElementChild;close.textContent='×';close.setAttribute('aria-label','Close free renewal');
  const ref=k.kind==='o'?'Order #'+k.id:'Key #'+k.id;
  content.classList.add('free-renewal-content');
  content.append(el('p',ref+' · '+(customer?.name||'Customer name unavailable'),'free-renewal-subtitle'));
  const charge=el('div','','free-renewal-charge');charge.append(el('span','Wallet charge'),el('strong','0 MMK'));content.append(charge);
  const form=el('form','','free-renewal-form'),edit=el('div','','free-renewal-edit'),review=el('section','','free-renewal-review');
  review.hidden=true;const quota=el('input'),days=el('input'),reason=el('textarea'),error=el('p','','vpn-form-error');
  error.setAttribute('role','alert');quota.type='number';quota.min='0.000001';quota.step='any';quota.value='10';
  days.type='number';days.min='1';days.max='3650';days.value='30';
  reason.required=true;reason.minLength=3;reason.maxLength=240;reason.placeholder='Enter reason';
  function policyGroup(title,name,options,input,unit){
   const box=el('fieldset','','free-renewal-policy'),legend=el('legend'),heading=el('span','','free-renewal-policy-heading'),segments=el('div','','free-renewal-segments');
   heading.append(iconNode(name.startsWith('free-quota')?'storage':'clock'),el('span',title));legend.append(heading);
   const radios=[];
   for(const [value,text] of options){
    const l=el('label'),r=el('input');r.type='radio';r.name=name;r.value=value;r.checked=value==='keep';
    l.append(r,el('span',text));segments.append(l);radios.push(r);
   }
   const field=el('label','','free-renewal-number');input.setAttribute('aria-label',title+' '+unit);
   const unlimited=el('input');unlimited.type='checkbox';const unlimitedLabel=el('label');unlimitedLabel.append(unlimited,el('span',title==='Data quota'?'Unlimited data':'Unlimited validity'));
   field.append(input,el('span',unit));box.append(legend,segments,unlimitedLabel,field);
   const sync=()=>{const keep=radios.find(r=>r.checked)?.value==='keep';unlimited.disabled=keep;if(keep)unlimited.checked=false;input.disabled=keep||unlimited.checked;input.required=!input.disabled};
   box.addEventListener('change',sync);sync();
   return {box,unlimited:()=>unlimited.checked,value:()=>radios.find(r=>r.checked)?.value||'keep'};
  }
  const data=policyGroup('Data quota','free-quota-'+k.id,[['keep','Keep'],['add','Add'],['replace','Replace']],quota,'GB');
  const time=policyGroup('Validity','free-time-'+k.id,[['keep','Keep'],['add','Add'],['replace','Reset']],days,'days');
  const policies=el('div','','free-renewal-policies');policies.append(data.box,time.box);
  const reasonLabel=label('Reason (required)',reason);edit.append(policies,reasonLabel);
  const footer=el('div','','free-renewal-footer'),cancel=btn('Cancel',()=>d.close()),preview=button('Review renewal',{variant:'primary'});preview.type='submit';
  const back=btn('Back to edit',()=>{if(busy)return;ticket='';review.hidden=true;edit.hidden=false;cancel.hidden=false;preview.hidden=false;back.hidden=true;confirm.hidden=true;error.textContent='';reason.focus()});
  const confirm=btn('Confirm renewal',async()=>{
   if(busy||!ticket)return;busy=true;confirm.disabled=true;back.disabled=true;
   try{
    if(!await confirmDialog('Confirm free renewal','Apply these terms without a wallet charge?'))return;
    const r=await post('/api/console/free-renewals/confirm',{review_token:ticket});ticket='';
    review.replaceChildren(el('p','Renewal #'+r.id+' · '+r.state));back.hidden=true;confirm.hidden=true;cancel.textContent='Done';cancel.hidden=false;load();
   }catch{ticket='';error.textContent='Outcome unavailable. Check renewal history before retrying.';back.hidden=true;confirm.hidden=true;cancel.hidden=false}
   finally{busy=false;confirm.disabled=false;back.disabled=false}
  },'primary');
  back.hidden=true;confirm.hidden=true;footer.append(cancel,preview,back,confirm);
  form.append(edit,review,error,footer);content.append(form);
  let ticket='',busy=false;
  form.addEventListener('input',()=>{ticket='';review.replaceChildren()});
  form.onsubmit=async e=>{
   e.preventDefault();if(busy||edit.hidden)return;
   if(data.value()==='keep'&&time.value()==='keep'){error.textContent='Choose a quota or validity change.';return}
   if(!reason.value.trim()||reason.value.trim().length<3){error.textContent='Enter a reason of at least 3 characters.';reason.focus();return}
   busy=true;preview.disabled=true;error.textContent='';
   try{
    if(!await verify())return;
    const p=await post('/api/console/free-renewals/preview',{kind:k.kind,key_id:k.id,quota_gb:quota.disabled?'10':quota.value,days:days.disabled?'30':days.value,unlimited_data:String(data.unlimited()),unlimited_validity:String(time.unlimited()),reason:reason.value,data_policy:data.value(),time_policy:time.value()});
    ticket=p.review_token;
    // The signed preview contains the server's verified before snapshot. Decode for display only.
    // Confirmation always submits the original token for server-side verification.
    let before;
    try{const b64=ticket.split('.')[0].replace(/-/g,'+').replace(/_/g,'/');before=JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(b64),c=>c.charCodeAt(0)))).Review?.Before}catch{}
    const fact=(name,a,b)=>{const row=el('div','','free-renewal-review-row');row.append(el('strong',name),el('span',a),el('span',b));return row};
    review.replaceChildren(el('h3','Review renewal'),fact('Terms','Current','Proposed'),
     fact('Quota',before?quotaText(before.Quota,true):'Unavailable',quotaText(p.new_quota_bytes,true)),
     fact('Expiry',before?expiryText(before.Expiry):'Unavailable',expiryText(p.new_expiry_ms)),
     el('p','Wallet charge · 0 MMK','free-renewal-charge'));
    edit.hidden=true;review.hidden=false;cancel.hidden=true;preview.hidden=true;back.hidden=false;confirm.hidden=false;back.focus();
   }catch{ticket='';error.textContent='Preview unavailable. Check the terms and panel status.'}
   finally{busy=false;preview.disabled=false}
  };
 }
 async function keyAutomation(k){
  const {d,content}=dialog('Key renewal consent');content.append(el('p','Loading…'));
  try{
   const data=await get('/api/console/keys/'+k.kind+'/'+k.id+'/automation');if(!d.open)return;content.replaceChildren();
   content.append(el('p','Only the customer can grant or revoke consent through Telegram. Administrators can suspend an existing mandate.'));
   if(!data.items.length)content.append(el('p','No consent recorded.'));
   for(const m of data.items){
    const row=el('div','','shop-detail-list');
    row.append(el('p',m.state+' · '+money(m.price_mmk)+' · '+m.consented_at),
     el('p','Trigger · '+m.trigger+' ('+m.trigger_value+')'),
     el('p','Data · '+m.data_policy+' · Time · '+m.time_policy),
     el('p','Per execution limit · '+money(m.max_per_execution_mmk)+' · Budget · '+money(m.spending_limit_mmk)+' · Maximum runs · '+m.max_executions));
    if(m.state==='active'&&can('keys'))row.append(btn('Suspend',async()=>{
     if(!await confirmDialog('Suspend automatic renewal','The customer’s consent record will be retained.'))return;
     if(!await verify())return;
     try{await post('/api/admin/automation/mandates/'+m.id+'/suspend',{reason:'Suspended from key review'});d.close();keyAutomation(k)}
     catch{row.append(el('p','Suspension unavailable.'))}
    }));
    if(['active','suspended'].includes(m.state))row.append(btn('Revoke authorization',async()=>{
     if(!await confirmDialog('Revoke automatic renewal','The customer must give fresh consent to enable it again.'))return;
     if(!await verify())return;
     try{await post('/api/console/keys/'+k.kind+'/'+k.id+'/automation/'+encodeURIComponent(m.id)+'/revoke',{});d.close();keyAutomation(k)}
     catch{row.append(el('p','Revocation unavailable.'))}
    }));
    content.append(row);
   }
  }catch{content.replaceChildren(el('p','Consent status unavailable.'))}
 }

 async function planForm(p){

  try{const groups=await groupChoices();if(!groups.length){statusLine.textContent='No server groups available';return}

   const group=p?.group_id??groups[0][0];

   form(p?'Edit plan':'Add plan',[...(!p?[['group_id','Server group','text',group,groups]]:[]),['code','Stable code','text',p?.code],['name','Plan name','text',p?.name],['quota_gb','Quota GB','text',p?.quota_gb??'1'],['validity_days','Validity days','number',p?.validity_days??30],['unlimited_data','Data mode','text',String(Boolean(Number(p?.unlimited_data)||p?.unlimited_data===true)),[['false','Limited'],['true','Unlimited']]],['unlimited_validity','Validity mode','text',String(Boolean(Number(p?.unlimited_validity)||p?.unlimited_validity===true)),[['false','Limited'],['true','Unlimited']]],['price_mmk','Price MMK','number',p?.price_mmk],['device_limit','Device limit','number',p?.device_limit],['active','Status','text',p?String(!!p.active):'true',[['true','Active'],['false','Inactive']]]],

    async data=>{const g=p?.group_id??data.group_id;delete data.group_id;await post('/api/groups/'+g+'/plans'+(p?'/'+p.id:''),data,p?'PUT':'POST')});

  }catch{statusLine.textContent='Groups unavailable'}

 }

 function accountForm(a){

  form(a?'Edit payment account':'Add payment account',[['name','Account name','text',a?.name],['account_number','Account number','text',a?.account_number],['instructions','Instructions','text',a?.instructions||' '],['active','Status','text',String(a?!!a.active:true),[['true','Active'],['false','Inactive']]],['qr_file','Optional QR image','file']],

   async (data,inputs)=>{const file=inputs.qr_file.files[0];if(file){if(file.size>512000||!['image/png','image/jpeg'].includes(file.type))throw Error('Invalid image');data.qr=await new Promise((resolve,reject)=>{const r=new FileReader();r.onload=()=>resolve(String(r.result).split(',')[1]);r.onerror=reject;r.readAsDataURL(file)})}await post('/api/console/payment-accounts/'+(a?.id??0),data)}, {sensitive:true,description:'Confirm payment account settings. Existing top-up records are preserved.'});

 }

 function adjustment(c){const nonce=crypto.randomUUID();form('Wallet adjustment',[['delta_mmk','Signed MMK amount','number'],['reason','Reason']],data=>post('/api/finance/wallet/'+c.id,{...data,idempotency_key:nonce}),{sensitive:true,description:'This creates a ledger entry. The wallet balance cannot be overwritten.'})}


 function issue(c){return openKeyIssuance({open:dialog,get,post,verify,permissions:session.permissions,customer:c,csrf:session.csrf,onComplete:load})}

 async function customerDetail(c){

  const {content,d}=dialog(c.name||'Customer '+c.id);
  const identity=detailGrid();identity.append(detailTile('Telegram ID',c.id),detailTile('Username',c.username?'@'+c.username:'Unavailable'));content.append(identity);

  if(can('wallet'))content.append(el('p','Wallet · '+value('balance_mmk',c.balance_mmk)),btn('Adjust wallet',()=>adjustment(c)));

  if(can('keys'))content.append(btn('Issue key',()=>issue(c)));

  for(const [resource,title,permission] of [['keys','Keys','keys'],['orders','Orders','keys'],['renewals','Renewals','renewals'],['topups','Top-ups','payments'],['transactions','Wallet history','wallet']]){

   if(!can(permission))continue;const section=el('details'),summary=el('summary',title),list=el('div','','shop-detail-list');section.append(summary,list);content.append(section);let loaded=false;

   section.ontoggle=async()=>{if(!section.open||loaded)return;loaded=true;list.textContent='Loading…';try{const data=await get('/api/console/shop/'+resource+'?customer_id='+c.id+'&limit=25');if(!d.open)return;list.replaceChildren();if(!data.items.length)list.append(el('p','No records'));for(const item of data.items){const row=detailFields(item,resource);if(resource==='keys'&&can('renewals')&&can('customers'))row.append(btn('Renewal consent',()=>keyAutomation(item)));if(resource==='keys'&&can('renewals')&&can('keys'))row.append(btn('Free renewal',()=>freeRenewal(item,c)));if(resource==='keys'&&can('keys')&&can('panels')&&['o','f'].includes(item.kind))row.append(btn('Expired key review',()=>cleanupReview(item)));list.append(row)}}catch{list.textContent='Unavailable';loaded=false}};

  }

 }


 function cleanupReview(item){
  const kind=item.kind==='o'?'order':item.kind==='f'?'free':'';
  if(!kind||!Number.isSafeInteger(Number(item.id))||Number(item.id)<1)return;
  const {d,content}=dialog('Expired key review'),path=kind+'/'+encodeURIComponent(item.id);
  let snapshot=null,busy=false;
  async function refresh(){
   content.replaceChildren(el('p','Loading review evidence�'));
   try{
    const data=await get('/api/key-retention/preview/'+path);
    if(!d.open)return;snapshot=data;content.replaceChildren();
    const grid=detailGrid();
    for(const [label,value] of [['Key ID',data.key_id],['Panel',data.panel_id],['Inbound',data.inbound_id],['Review status',data.review_state],['Panel connectivity',data.connectivity],['Identity verified',data.identity_verified?'Yes':'No'],['Retention elapsed',data.retention_elapsed?'Yes':'No'],['Pending renewal',data.pending_renewal?'Yes':'No'],['Expiry',data.confirmed_expiry_ms?new Date(data.confirmed_expiry_ms).toLocaleString():'Unavailable'],['Retention until',data.retention_until?new Date(data.retention_until).toLocaleString():'Unavailable']])
      grid.append(detailTile(label,value));
    content.append(grid,el('p','Remote deletion is unavailable. Review records do not delete or disable the VPN client.'));
    if(data.blocking_reasons?.length)content.append(el('p','Evidence limitations: '+data.blocking_reasons.join(', ').replaceAll('_',' ')));
    const error=el('p','','vpn-form-error');error.setAttribute('role','status');
    const next=data.review_state==='none'?['pending_review']:data.review_state==='pending_review'?['reviewed','deferred','rejected']:data.review_state==='reviewed'?['awaiting_remote_status','deferred','manual_intervention']:['pending_review'];
    for(const state of next){
     const action=btn(state.replaceAll('_',' '),async()=>{
      if(busy)return;busy=true;action.disabled=true;
      try{
       if(!await verify())return;
       await post('/api/key-retention/review/'+path,{expected_state:data.review_state,expected_revision:String(data.review_revision),state,confirm:'true'});
       await refresh();
      }catch{error.textContent='Review could not be saved. Refresh the evidence before retrying.'}
      finally{busy=false;action.disabled=false}
     });content.append(action);
    }
    content.append(btn('Refresh evidence',refresh),error);
   }catch{if(d.open){snapshot=null;content.replaceChildren(el('p','Cleanup evidence unavailable.'),btn('Retry',refresh))}}
  }
  refresh();
 }

 function detailFields(item,resource){
  const box=detailGrid();
  for(const key of fields[resource]||Object.keys(item)){
   if(item[key]===undefined)continue;
   const change=key==='delta_mmk',text=change?signedMoney(item[key],money):value(key,item[key]);
   box.append(detailTile(labels[key]||key.replaceAll('_',' '),text,{tone:change?financialTone(item[key]):'',wide:change||['reason','instructions'].includes(key)}));
  }
  return box;
 }

 function detail(item){

  if(page==='customers')return customerDetail(item);
  if(page==='wallet'){
   const longName=recordName(page,item).length>32;
   const {d,content}=dialog(longName?'Wallet details':recordName(page,item)+' · wallet');d.classList.add('wallet-detail-dialog');
   const close=d.querySelector(':scope > button:last-child'),footer=el('div','','wallet-detail-footer');
   close.before(footer);footer.append(close);
   const dismiss=button('Close dialog',{variant:'icon',icon:'×'});dismiss.onclick=()=>d.close();
   d.querySelector(':scope > h2').append(dismiss);
   const tiles=el('div','','wallet-detail-tiles');
   for(const [label,key] of [['Customer ID','id'],['Name','name'],['Wallet balance','balance_mmk']]){
    const tile=el('div','','wallet-detail-tile'+(key==='balance_mmk'?' wallet-detail-balance':''));
    if(longName&&key==='name')tile.classList.add('wallet-detail-long-name');
    tile.append(el('span',label,'muted'),el('strong',value(key,item[key])));tiles.append(tile);
   }
   content.append(tiles);
   if(can('customers'))footer.append(btn('Adjust wallet',()=>adjustment(item),'primary'));
   return;
  }

  const {content}=dialog(recordPages.has(page)?recordName(page,item)+' · '+page:(labels[fields[page][0]]||page)+' · '+item.id);content.append(detailFields(item,page));

  if(page==='redeem'&&can('keys')){
   const feedback=el('p','','vpn-status');feedback.setAttribute('role','status');
   content.append(btn('Copy code',()=>copyRedeemCode(item,feedback)),feedback);
   for(const action of redeemActions(item).filter(a=>!['View details','Copy code'].includes(a.label)))
    content.append(btn(action.label,action.onClick,action.danger?'danger':'outline'));
  }

  if(page==='plans'){

   content.append(btn('Edit plan',()=>planForm(item)),btn('Delete plan',()=>deletePlan(item),'danger'));

  }

  if(page==='accounts'){content.append(btn('Edit account',()=>accountForm(item)),btn('Delete account',()=>deleteAccount(item),'danger'));if(item.has_qr){const img=el('img','','shop-qr');img.src='/api/console/payment-accounts/'+item.id+'/qr';img.alt='Payment QR';content.append(img)}}



  if(page==='topups'&&item.has_proof){const img=el('img','','shop-qr');img.alt='Submitted payment proof';img.src='/api/console/topups/'+item.id+'/proof';img.onerror=()=>img.replaceWith(el('p','Payment proof unavailable'));content.append(img)}

  if(page==='topups'&&item.status==='pending')for(const decision of ['approve','reject'])content.append(btn(decision==='approve'?'Approve':'Reject',()=>form(decision+' top-up',[['reason','Review reason']],data=>post('/api/finance/topups/'+item.id,{decision,...data}),{sensitive:true,description:decision+' '+money(item.amount_mmk)+' for '+item.customer_name+'?'})));

  if(page==='renewals'&&item.status==='pending')content.append(btn('Review renewal',()=>reviewRenewal(item)));

  if(page==='orders'&&item.status==='completed'&&can('keys')&&can('panels'))content.append(btn('Expired key review',()=>cleanupReview({kind:'o',id:item.id})));
  if(page==='orders'&&['uncertain','recovery','failed'].includes(item.status)&&can('keys')){const link=el('a','Open Operations Center');link.href='#operations';content.append(link)}

 }

 function renderItems(data){

  const items=data.items;if(!items.length)return stateCard('No records','No matching records.');

  if(view==='list'){

   const wrap=el('div','','vpn-table-wrap'),table=el('table','','vpn-table'),thead=el('thead'),tr=el('tr');

   const columns=recordPages.has(page)?[page==='wallet'?'name':'customer_name',recordAmount[page],...fields[page].filter(k=>!['name','customer_name',recordAmount[page]].includes(k))]:fields[page];
   const hasActions=['redeem','plans','accounts'].includes(page);
   for(const key of columns)tr.append(el('th',labels[key]||key));if(hasActions)tr.append(el('th','Actions'));thead.append(tr);table.append(thead);const tbody=el('tbody');

   for(const item of items){const row=el('tr');for(const [i,key] of columns.entries()){const cell=el('td');cell.dataset.label=labels[key]||key;cell.append(i===0?btn(recordPages.has(page)?recordName(page,item):value(key,item[key]),()=>detail(item),'ghost'):document.createTextNode(value(key,item[key])));row.append(cell)}if(hasActions){const cell=el('td');cell.dataset.label='Actions';cell.append(OverflowMenu(page+' actions',managementActions(item)));row.append(cell)}tbody.append(row)}table.append(tbody);wrap.append(table);return wrap;

  }

  const grid=el('div','','shop-grid hc-card-grid');

  for(const item of items){
   if(page==='redeem'){grid.append(redeemCard(item));continue}
   if(recordPages.has(page)){
    const facts=[(page==='wallet'?'Customer ID':'Record ID')+' · '+value('id',item.id)];
    for(const key of fields[page]){
     if(['id','name','customer_name',recordAmount[page],'status'].includes(key)||item[key]==null||item[key]==='')continue;
     const v=['created','created_at'].includes(key)?recordDate(item[key]):key==='duration_days'?item[key]+' days':value(key,item[key]);
     facts.push((labels[key]||key)+' · '+v);
    }
    const card=CompactRecord({title:recordName(page,item),status:item.status?cardStatus(item.status,recordTone(item.status)):null,primary:recordMoney(page,item),facts,open:()=>detail(item)});
    card.classList.add('shop-card','shop-record-card');
    if(page==='transactions')card.querySelector('.compact-record-primary').dataset.tone=financialTone(item.delta_mmk);
    if(page==='wallet'&&can('customers')){
     card.querySelector('.record-action-grid').append(recordQuickAction('Adjust wallet',()=>adjustment(item),'wallet'));
    }
    grid.append(card);continue;
   }

   const card=cardSurface(el('article','','shop-card')),keys=fields[page],head=cardHeader(),

    title=btn(value(keys[0],item[keys[0]]),()=>detail(item),'ghost');

   title.classList.add('shop-card-title');head.append(title);recordHeaderIcon(head);

   const state=item.status??(item.active!==undefined?(item.active?'Active':'Inactive'):null);

   if(state)head.append(cardStatus(state,['active','completed','approved','Active'].includes(state)?'success':['failed','rejected'].includes(state)?'error':'warning'));

   card.append(head);

   const meta=keys.slice(1).filter(k=>item[k]!==undefined&&!['status','active'].includes(k)).map(k=>{
    const v=item[k];if(k==='quota_gb')return item.unlimited_data?'Unlimited':v+' GB';if(k==='validity_days'||k==='duration_days')return item.unlimited_validity?'Unlimited':v+' days';
    if(k==='device_limit')return v+' devices';if(k.endsWith('_mmk'))return value(k,v);
    return (labels[k]||k)+' · '+value(k,v);
   });

   if(page==='plans'&&item.price_mmk!=null){
    card.append(el('strong',money(item.price_mmk),'compact-record-primary'));
    const limits=[item.quota_gb!=null?(item.unlimited_data?'Unlimited data':item.quota_gb+' GB'):null,item.validity_days!=null?(item.unlimited_validity?'Unlimited validity':item.validity_days+' days'):null,item.device_limit!=null?item.device_limit+' devices':null];
    card.append(recordTiles(['Quota · '+(limits[0]||'Unavailable'),'Validity · '+(limits[1]||'Unavailable'),
     'Devices · '+(limits[2]||'Unavailable'),'Server group · '+(item.group_name||'Unavailable')]));
   }else card.append(cardBody(recordTiles(meta)));

   const actions=managementActions(item);

   if(actions.length){
    const footer=cardFooter();footer.classList.add('record-actions');
    footer.append(recordActionGrid(OverflowMenu('Actions',actions)));
    card.append(footer);
   }else{
    const footer=el('div','','record-action-grid');footer.append(recordQuickAction('Details',()=>detail(item),'eye'));card.append(footer);
   }

   card.addEventListener('click',e=>{if(!e.target.closest('button,summary,details,a'))detail(item)});grid.append(card)

  }return grid;

 }

 async function load(){

  controller?.abort();controller=new AbortController();const signal=controller.signal;body.replaceChildren();statusLine.textContent='';toolbar.freshness.update('loading');

  const bar=CompactActionBar(ViewSwitcher(view,v=>{view=v;load()}),statusLine);body.append(bar);

  const input=el('input');input.type='search';input.placeholder='Search';input.setAttribute('aria-label','Search '+page);input.value=search;

  const run=()=>{search=input.value.trim();offset=0;load()};

  const filters=FilterToolbar({search:input,onSearch:run,titleBar:head,onFilter:['customers','orders','renewals','topups','transactions'].includes(page)?()=>{

   const {d,content}=dialog('Filters');

   if(page==='transactions'){

    const a=el('input'),b=el('input'),k=el('select');a.type=b.type='date';a.value=from;b.value=to;

    for(const [v,t] of [['','All types'],['credit','Credit'],['debit','Debit']]){const o=el('option',t);o.value=v;k.append(o)}k.value=kind;

    content.append(label('From',a),label('To',b),label('Type',k),btn('Apply',()=>{if(a.value&&b.value&&a.value>b.value){b.setCustomValidity('End date must follow start date');b.reportValidity();b.setCustomValidity('');return}from=a.value;to=b.value;kind=k.value;offset=0;d.close();load()},'primary'));d.classList.add('vpn-filter-sheet');return;

   }

   const s=el('select');for(const v of (page==='customers'?['','active','blocked']:['','pending','completed','approved','rejected','failed','unknown','reserved','recovery','refunded','declined'])){const o=el('option',v||'All statuses');o.value=v;s.append(o)}s.value=status;content.append(label('Status',s),btn('Apply',()=>{status=s.value;offset=0;d.close();load()},'primary'));d.classList.add('vpn-filter-sheet');

  }:null});body.append(filters);

  const results=el('div');body.append(results);

  try{const resource=page;const data=await get('/api/console/shop/'+resource+'?'+new URLSearchParams({search,status,offset,limit:25,...(page==='transactions'?{from,to,type:kind}:{})}),signal);if(signal.aborted)return;

   toolbar.freshness.update('fresh');

   if(page==='transactions'){
    const totals=CompactMetricGrid({layout:'pair',className:'shop-metric-summary'});
    for(const [label,value,tone] of [['Ledger credits',data.credits_mmk,'success'],['Ledger debits',data.debits_mmk,'warning']]){
     const card=cardSurface(el('section','','shop-summary-card'),{kind:'metric'});card.dataset.tone=tone;
     card.append(cardHeader(el('h3',label)),el('strong',money(value),'metric-value'));totals.append(card);
    }
    results.append(totals);
   }

   results.append(renderItems(data));

   if(data.total>25||offset>0){const pager=el('div','','vpn-pagination'),prev=btn('Previous',()=>{offset=Math.max(0,offset-25);load()}),next=btn('Next',()=>{offset+=25;load()});prev.disabled=offset===0;next.disabled=offset+25>=data.total;pager.append(prev,el('span',data.total?`${offset+1}–${Math.min(offset+25,data.total)} / ${data.total}`:'0'),next);body.append(pager);}

  }catch{if(!signal.aborted){toolbar.freshness.update('unavailable');statusLine.textContent='Unavailable';results.append(stateCard('Unavailable','Check permissions or try again.'))}}

 }

 load();return ()=>{disposed=true;controller?.abort();toolbar.dispose();for(const d of dialogs)d.close()};

}

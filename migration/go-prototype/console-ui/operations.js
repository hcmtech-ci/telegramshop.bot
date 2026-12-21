import {request} from './api.js';
import {element as el,confirmDialog,stateCard} from './components.js';
import {button} from './buttons.js';
import {presentVerification} from './security-dialog.js';
import {AuditRecords} from './admin-overlays.js';
import {CompactStatusBar} from './compact-status.js';
import {cardSurface,cardHeader,cardBody,cardMetadata,cardStatus,CompactTimeline,recordHeaderIcon,recordTiles,recordQuickAction} from './compact-card.js';
import {PageToolbar,ViewSwitcher,CompactActionBar,FilterToolbar,CompactUnderlineTabs} from './management-ui.js';

const requirements={
 checkout:['keys','renewals','customers'],manual:['keys','renewals','customers'],
 free_key:['keys','renewals','customers'],renewal:['keys','renewals','customers'],
 topup:['customers','payments','wallet'],capacity:['customers'],
 notification:['keys','renewals','customers','payments','wallet','panels','monitoring']
};
export const canReadKind=(permissions,kind)=>!!requirements[kind]?.every(p=>permissions[p]===true);
export const canReadNotifications=p=>canReadKind(p,'notification');
let pendingOperation=null;
export function queueOperation(kind,id){pendingOperation={Kind:kind,ID:id}}
export function clearOperationReadState(){pendingOperation=null}
const tones={completed:'success',complete:'success',approved:'success',confirmed:'success',observed:'success',failed:'error',rejected:'error',unknown:'neutral',recovery:'warning',uncertain:'warning',pending:'warning',reserved:'warning',working:'processing',paused:'warning',manual_review:'warning'};
const titles={checkout:'Customer checkout',manual:'Manual issuance',free_key:'Free key',renewal:'Key renewal',topup:'Wallet top-up',capacity:'Capacity reservation',notification:'Notification delivery'};
const label=s=>String(s??'Unavailable').replaceAll('_',' ');
const action=(text,fn,variant='outline')=>{const b=button(text,{variant});b.onclick=fn;return b};
const timestamp=v=>{
 if(!v)return 'Unavailable';
 const d=typeof v==='number'?new Date(v*1000):new Date(v);
 return Number.isNaN(d.getTime())?'Unavailable':d.toLocaleString();
};
const keyOf=(kind,id)=>kind+':'+id;
const meta=(name,v)=>name+' · '+(v==null||v===''?'Unavailable':v);
function dialog(title){
 const d=el('dialog','','drawer vpn-drawer ops-drawer'),h=el('h2',title),body=el('div','','vpn-drawer-content');
 h.id='ops-'+crypto.randomUUID();d.setAttribute('aria-labelledby',h.id);if(title.endsWith('filters'))d.classList.add('vpn-filter-sheet');
 d.append(h,body,action('Close',()=>d.close(),'secondary'));document.body.append(d);
 d.addEventListener('close',()=>d.remove(),{once:true});d.showModal();return {d,body};
}
export async function updateNoticeBadge(session){
 const bell=document.getElementById('notice');if(!bell)return;
 bell.removeAttribute('data-count');bell.setAttribute('aria-label','Notifications');
 if(!canReadNotifications(session.permissions)){bell.hidden=true;return}
 bell.hidden=false;
 try{
  const page=await request('/api/console/notifications');
  const count=page.unread;
  if(!bell.isConnected)return;
  if(count)bell.dataset.count=String(count);
  bell.setAttribute('aria-label',count?count+' unread notifications':'Notifications');
  bell.title='Notifications';
 }catch{bell.title='Notification status unavailable';bell.setAttribute('aria-label','Notifications unavailable')}
}
export async function verify(session){
 const {d,body}=dialog('Verify your session');
 return new Promise(resolve=>{
  let ok=false;const form=el('form','','vpn-form'),pass=el('input'),factor=el('input'),err=el('p','','vpn-form-error');
  pass.type='password';pass.autocomplete='current-password';pass.required=true;factor.autocomplete='one-time-code';
  const pl=el('label','Password'),fl=el('label','Authenticator or recovery code if enabled');pl.append(pass);fl.append(factor);
  const submit=button('Verify',{variant:'primary'});submit.type='submit';form.append(pl,fl,submit,err);body.append(form);presentVerification(d,form,err,submit);
  d.addEventListener('close',()=>{pass.value='';factor.value='';resolve(ok)},{once:true});
  form.onsubmit=async e=>{
   e.preventDefault();if(submit.disabled)return;submit.disabled=true;
   try{await request('/api/security/reauthenticate',{method:'POST',body:{password:pass.value,factor:factor.value},csrf:session.csrf});
    session.csrf=(await request('/api/console/session')).csrf;ok=true;d.close()}
   catch{err.textContent='Verification failed';pass.value='';factor.value=''}finally{submit.disabled=false}
  };
 });
}
export function mountOperations(root,page,session,head){
 let auditActor='',auditKind='',auditBefore=0,auditStack=[],readFilter='all',disposed=false,controller=null,kind=page==='notifications'?'notification':'checkout',state='',customer='',search='',after=0,stack=[],view='cards',tab=page==='notifications'?'notifications':page==='allocation'?'allocation':'operations';
 const permissions=session.permissions,available=Object.keys(requirements).filter(k=>canReadKind(permissions,k));
 if(!available.includes(kind))kind=available[0]||'';
 const toolbar=PageToolbar(head,{onRefresh:()=>load()});
 const get=(path,signal)=>request(path,{signal}),post=(path,body)=>request(path,{method:'POST',body,csrf:session.csrf,timeout:45000});
 let statusBar=null;
 const tabs=el('div','','ops-tabs-host'),body=el('div','','ops-body');body.id='operations-tab-panel';body.setAttribute('role','tabpanel');root.append(tabs,body);
 const reset=()=>{after=0;stack=[]};
 function switchTab(next){tab=next;auditBefore=0;auditStack=[];reset();search='';state='';customer='';if(next==='notifications')kind='notification';else if(next==='recovery'&&!['checkout','manual','free_key','renewal'].includes(kind))kind=available.find(k=>['checkout','manual','free_key','renewal'].includes(k))||kind;else if(!available.includes(kind)||kind==='notification')kind=available.find(k=>k!=='notification')||kind;load()}
 function setTabs(){
  const focused=tabs.contains(document.activeElement),viewFocused=!!document.activeElement?.closest('.management-view-switcher'),canAudit=canReadKind(permissions,'checkout'),canAllocate=permissions.panels===true;
  const options=[];
  if(available.some(k=>k!=='notification'))options.push({id:'operations',label:'Operations'});
  if(canAudit){options.push({id:'recovery',label:'Recovery'});options.push({id:'audit',label:'Audit History',compact:'Audit',inMore:true})}
  if(canAllocate)options.push({id:'allocation',label:'Allocation History',compact:'Allocation',inMore:true});
  if(canReadNotifications(permissions))options.push({id:'notifications',label:'Notifications',compact:'Alerts',inMore:true});
  if(page==='notifications')options.splice(0,options.length,{id:'notifications',label:'Notifications'});
  const bar=CompactUnderlineTabs(options,tab,switchTab,{label:'Operations sections',panel:body.id});statusBar?.dispose();statusBar=null;
  const row=el('div','','ops-navigation-row'),statusSlot=el('div','','ops-status-slot');
  if(page!=='notifications')row.append(bar);else row.classList.add('ops-single-nav');
  if(['operations','recovery','notifications'].includes(tab)){
   row.append(ViewSwitcher(view,v=>{view=v;load()}));
  }
  tabs.replaceChildren(row,statusSlot);
  body.removeAttribute('aria-labelledby');body.setAttribute('aria-label',options.find(x=>x.id===tab)?.label||'Operations');
  if(viewFocused){row.querySelector('[aria-pressed=true]')?.focus()}
  else if(focused){const selected=bar.querySelector('[aria-selected=true]');if(selected?.getClientRects().length)selected.focus();else bar.querySelector('summary')?.focus()}
 }

 function select(labelText,values,value,change){
  const l=el('label',labelText),s=el('select');
  for(const [id,text] of values){const o=el('option',text);o.value=id;s.append(o)}s.value=value;s.onchange=()=>change(s.value);l.append(s);return l;
 }
 async function history(kind,id,signal){
  let all=[],cursor=0;
  for(let i=0;i<20;i++){
   const rows=await get('/api/recovery/operations/'+kind+'/'+id+'/history'+(cursor?'?after='+cursor:''),signal);
   if(!Array.isArray(rows))throw Error('History unavailable');all.push(...rows);
   if(rows.length<50)return {rows:all,complete:true};
   const next=rows.at(-1).Revision;if(!Number.isSafeInteger(next)||next<=cursor)break;cursor=next;
  }
  return {rows:all,complete:false};
 }
 async function openItem(item){
  const k=item.Kind||item.kind,id=item.ID??item.id;
  if(!canReadKind(permissions,k)||!Number.isSafeInteger(id)||id<1)return;
  const {d,body:content}=dialog((item.CustomerName||titles[k]||label(k))+' · #'+id);
  d.classList.add('ops-detail-dialog');
  const heading=d.querySelector(':scope > h2'),header=el('div','','ops-detail-heading');
  heading.before(header);header.append(heading);
  const footer=el('div','','ops-detail-footer'),close=d.querySelector(':scope > button:last-child');
  close.before(footer);footer.append(close);
  const dismiss=button('Close dialog',{variant:'icon',icon:'×'});dismiss.onclick=()=>d.close();header.append(dismiss);
  content.append(el('p','Loading…'));
  try{
   const detail=await get('/api/recovery/operations/'+k+'/'+id);
   if(!d.open)return;
   let audit={rows:[],complete:false},canReview=['checkout','manual','free_key','renewal'].includes(k);
   if(canReview)audit=await history(k,id);
   if(!d.open)return;
   header.append(cardStatus('Operation · '+label(detail.state),tones[detail.state]||'neutral'));
   const facts=el('div','','ops-detail-facts');
   for(const [name,value] of [['Customer ID',detail.customer],['Panel',detail.panel],['Inbound',detail.inbound]]){
    const fact=el('div','','ops-detail-fact');fact.append(el('span',name,'muted'),el('strong',value==null||value===''?'Unavailable':String(value)));facts.append(fact);
   }
   const notes=el('div','','ops-detail-notes');
   notes.append(el('p','Classification · '+label(detail.classification)),el('p','Emergency Stop · '+(typeof detail.emergency_stop==='boolean'?(detail.emergency_stop?'Active':'Inactive'):'Unknown')));
   content.replaceChildren(facts,notes);
   if(['topup','capacity','notification'].includes(k)){
    const timeline=el('div','','ops-timeline');timeline.append(el('h3','Recorded evidence'));
    content.append(timeline);
    try{const evidence=await get('/api/console/evidence/'+k+'/'+id);if(!d.open)return;
     if(!evidence.items?.length)timeline.append(el('p','No historical evidence recorded.'));
     for(const row of evidence.items||[]){
      const record=el('div','','ops-evidence-record');
      record.append(cardStatus('Evidence · '+label(row.State),tones[row.State]||'neutral'),
       el('span',timestamp(row.At)),el('span',label(row.Source)));
      if(row.Before)record.append(el('span',meta('Previous',label(row.Before))));
      timeline.append(record);
     }
    }catch{timeline.append(el('p','Evidence unavailable.'))}
   }
   if(k==='notification'){
    if(['success','warning','error','recovery'].includes(detail.notification_category)){
     const category=detail.notification_category;
     const categoryRow=el('div','','ops-category');categoryRow.append(el('span','Notification category','muted'),cardStatus(label(category),category==='recovery'?'warning':category));notes.append(categoryRow);
    }
    if(detail.notification_created_at)notes.append(el('p','Created · '+timestamp(detail.notification_created_at)));
    let seen=item.Read===true;const readNote=el('p','Personal read state · '+(seen?'Read':'Unread'),'muted');notes.append(readNote);
    const toggle=action(seen?'Mark unread':'Mark read',async()=>{
     if(toggle.disabled)return;toggle.disabled=true;
     try{await request('/api/console/notifications/'+id+'/read',{method:'POST',body:{read:String(!seen)},csrf:session.csrf});
      seen=!seen;item.Read=seen;readNote.textContent='Personal read state · '+(seen?'Read':'Unread');toggle.textContent=seen?'Mark unread':'Mark read';updateNoticeBadge(session);load();
     }catch{toggle.textContent='Update failed · Retry'}finally{toggle.disabled=false}
    });
    footer.append(toggle);
    const linked=detail.related_operation;
    if(linked&&canReadKind(permissions,linked.kind)&&Number.isSafeInteger(linked.id)&&linked.id>0){
     footer.append(action('Open related operation',()=>{d.close();openItem({Kind:linked.kind,ID:linked.id})}));
    }
   }
   if(canReview){
    const rows=audit.rows,last=rows.at(-1),rev=last?.Revision||0,review=last?.After||'none';
    content.append(el('h3','Review · '+label(review)));
    const timeline=CompactTimeline('Operation and audit history');
    if(!rows.length)timeline.empty('No review history recorded.');
    for(const row of rows){
     const evidence=row.evidence?'Evidence · '+label(row.evidence.type)+' · '+label(row.evidence.freshness)+' · '+label(row.evidence.outcome):null;
     timeline.add(label(row.Action),[timestamp(row.At),meta('Actor',row.Actor||row.evidence?.identity),meta('Result',row.After),meta('Reason',label(row.Reason))],evidence);
    }
    content.append(timeline.element);
    if(audit.complete){
     const actions=review==='none'||review==='resolved'?['open']:review==='open'?['note','defer',...(detail.state==='unknown'||detail.state==='recovery'?['request_evidence']:[]),...(['completed','complete','refunded','declined'].includes(detail.state)?['resolve']:[])]:review==='deferred'?['open','note',...(['completed','complete','refunded','declined'].includes(detail.state)?['resolve']:[])]:[];
     if(actions.length){
      const form=el('form','','vpn-form'),reason=select('Reason',[['evidence_missing','Evidence missing'],['identity_conflict','Identity conflict'],['financial_conflict','Financial conflict'],['awaiting_panel','Awaiting panel'],['verified_terminal','Verified terminal']], 'evidence_missing',()=>{});
      const selectAction=select('Review action',actions.map(a=>[a,label(a)]),actions[0],()=>{}),submit=button('Save review',{variant:'primary'}),error=el('p','','vpn-form-error');submit.type='submit';error.setAttribute('role','alert');
      form.append(selectAction,reason,submit,error);content.append(form);
      form.onsubmit=async e=>{e.preventDefault();if(submit.disabled)return;const a=selectAction.querySelector('select').value,r=reason.querySelector('select').value;
       if(!await confirmDialog('Confirm review',label(a)+' · '+label(r)))return;if(!await verify(session))return;submit.disabled=true;
       try{await post('/api/recovery/operations/'+k+'/'+id+'/review',{revision:rev,action:a,reason:r,request_key:randomKey()});d.close();load();openItem(item)}
       catch{error.textContent='Review unavailable or changed. Refresh before retrying.'}finally{submit.disabled=false}
      };
     }
     if((['checkout','manual'].includes(k)&&detail.state==='unknown')||(k==='renewal'&&detail.state==='recovery')){
      content.append(action('Reconcile recorded target',async e=>{
       const b=e.currentTarget;if(b.disabled)return;
       if(!await confirmDialog('Reconcile operation','Compare the original recorded target. No new client or charge will be requested.'))return;
       if(!await verify(session))return;b.disabled=true;
       try{await post('/api/finance/'+(k==='renewal'?'renewals':'orders')+'/'+id,{decision:'reconcile',panel_id:detail.panel,inbound_id:detail.inbound});d.close();load();openItem(item)}
       catch{content.append(el('p','Reconciliation unavailable. The outcome may remain uncertain.'))}finally{b.disabled=false}
      }));
     }
     if(['checkout','manual'].includes(k)&&detail.state==='reserved'&&detail.classification==='awaiting_dispatch'&&review==='open'&&!detail.emergency_stop){
      content.append(action('Request controlled retry',async e=>{
       const b=e.currentTarget;if(b.disabled)return;
       if(!await confirmDialog('Request retry','The server must verify the original target and capacity again.'))return;
       if(!await verify(session))return;b.disabled=true;
       try{await post('/api/recovery/operations/'+k+'/'+id+'/retry',{request_key:randomKey()});d.close();load();openItem(item)}
       catch{content.append(el('p','Retry unavailable. Refresh the operation before taking further action.'))}finally{b.disabled=false}
      }));
     }
    }else content.append(el('p','History incomplete. Review actions unavailable.'));
    if(detail.classification==='ambiguous_remote_mutation')content.append(el('p','Remote outcome is uncertain. A new provisioning request is not permitted.'));
   }else content.append(el('p','Read-only projection. Use the owning workflow for settlement.'));
  }catch{if(d.open)content.replaceChildren(stateCard('Unavailable','Refresh to obtain current operation evidence.'))}
 }
 function randomKey(){
  const bytes=crypto.getRandomValues(new Uint8Array(32));return btoa(String.fromCharCode(...bytes)).replaceAll('+','-').replaceAll('/','_').replace(/=+$/,'');
 }
 function renderRows(items,render){
  const grid=el('div','','hc-card-grid ops-grid '+(view==='list'?'ops-list':''));
  for(const item of items)grid.append(render(item));body.append(grid);
 }
 function statusBadge(state){const text=state==='unknown'?'\u26a0 Unknown':state==='recovery'?'Needs reconciliation':state==='working'?'Processing':label(state);const badge=cardStatus(text,tones[state]||'neutral');badge.dataset.operationState=state;return badge}
 function operationCard(item){
  const c=cardSurface(el('article','','ops-card')),title=action(item.CustomerName||titles[item.Kind]||label(item.Kind),()=>openItem(item),'ghost');
  const head=recordHeaderIcon(cardHeader(),'operations');head.append(title,statusBadge(item.State));
  c.append(head,cardBody(recordTiles([label(item.Kind)+' · #'+item.ID,...(item.Customer?['Customer · #'+item.Customer]:[]),...(item.Panel?['Panel · #'+item.Panel]:[]),...(item.Inbound?['Inbound · #'+item.Inbound]:[])])));
  if(item.Kind==='notification')c.append(el('span',item.Read?'Read':'Unread','muted'));
  const actions=el('div','','record-action-grid');actions.append(recordQuickAction('Details',()=>openItem(item),'eye'));c.append(actions);
  c.addEventListener('click',e=>{if(!e.target.closest('button,a,summary'))openItem(item)});return c;
 }
 async function load(){
  if(disposed)return;controller?.abort();controller=new AbortController();const signal=controller.signal;toolbar.freshness.update('loading');
  setTabs();body.replaceChildren(el('p','Loading…','muted'));
  try{
   if(tab==='audit'){
    const query=new URLSearchParams();if(auditBefore)query.set('before',auditBefore);if(auditActor)query.set('actor',auditActor);if(auditKind)query.set('source',auditKind);if(search)query.set('q',search);
    const data=await get('/api/console/audit?'+query,signal);if(signal.aborted)return;toolbar.freshness.update('fresh');body.replaceChildren();
    const input=el('input');input.type='search';input.placeholder='Search audit history';input.value=search;input.setAttribute('aria-label','Search audit history');
    const filter=()=>{const {d,body:fields}=dialog('Audit filters'),form=el('form','','vpn-form');let nextKind=auditKind;
     form.append(select('Source',[['','All sources'],...['capacity','groups','health','emergency','manual','automation','recovery','plans','sync','finance'].map(k=>[k,label(k)])],auditKind,v=>nextKind=v));
     const actor=el('input');actor.inputMode='numeric';actor.value=auditActor;const l=el('label','Actor ID');l.append(actor);form.append(l);
     const apply=button('Apply filters',{variant:'primary'});apply.type='submit';form.append(apply);fields.append(form);
     actor.oninput=()=>actor.setCustomValidity('');form.onsubmit=e=>{e.preventDefault();if(actor.value&&!/^[1-9][0-9]*$/.test(actor.value)){actor.setCustomValidity('Enter a positive numeric ID');actor.reportValidity();return}
      auditActor=actor.value;auditKind=nextKind;auditBefore=0;auditStack=[];d.close();load()};};
    FilterToolbar({search:input,onSearch:()=>{search=input.value.trim();auditBefore=0;auditStack=[];load()},onFilter:filter,titleBar:head});
    body.append(el('p','Authorized operational audit history · read only','muted'));
    if(!data.items?.length)body.append(stateCard('No records','No matching audit records.'));
    else body.append(AuditRecords(['Event','Outcome','Actor','Source','Target','Time'],data.items.map(x=>[label(x.Action),label(x.Outcome),x.Actor||'System',x.Source,x.Target,timestamp(x.At)])));
    if(auditStack.length||data.has_more){const pager=el('div','','ops-pager'),prev=action('Previous',()=>{auditBefore=auditStack.pop()||0;load()}),next=action('Next',()=>{auditStack.push(auditBefore);auditBefore+=data.items.length;load()});prev.disabled=!auditStack.length;next.disabled=!data.has_more;pager.append(prev,next);body.append(pager)}return;
   }
   if(tab==='allocation'){
    const [decisions,alerts,reservations]=await Promise.all([get('/api/allocation/decisions',signal),get('/api/allocation/alerts',signal),get('/api/console/reservation-history',signal)]);
    if(signal.aborted)return;toolbar.freshness.update('fresh');body.replaceChildren(el('p','Latest allocation decisions and capacity alerts · read only','muted'));
    const render=(x,kind)=>{const c=cardSurface(el('article','','ops-card'));
     const fields=kind==='Decision'?['group_id','panel_id','inbound_id','created_at']:['kind','created_at','processed_at','failed_attempts'];
     c.append(cardHeader(el('strong',kind)),cardMetadata(fields.map(k=>meta(label(k),x[k]))));return c};
    body.append(el('h2','Allocation decisions'));renderRows(decisions||[],x=>render(x,'Decision'));
    body.append(el('h2','Capacity alert history'));renderRows(alerts||[],x=>render(x,'Alert'));
    body.append(el('h2','Reservation lifecycle'));
    const lifecycle=el('div');body.append(lifecycle);
    const renderEvent=x=>{const c=cardSurface(el('article','','ops-card'));c.append(cardHeader(el('strong',label(x.State))),cardMetadata([timestamp(x.At),meta('Group',x.Group||null),meta('Panel',x.Panel),meta('Inbound',x.Inbound),meta('Previous',x.Before||'Initial record')]));if(x.Kind&&canReadKind(permissions,x.Kind))c.append(action('Open operation',()=>openItem({Kind:x.Kind,ID:x.Operation})));return c};
    let events=reservations.items||[],more=reservations.has_more;
    const draw=()=>{lifecycle.replaceChildren();if(events.length){const grid=el('div','','hc-card-grid ops-grid');for(const event of events)grid.append(renderEvent(event));lifecycle.append(grid)}else lifecycle.append(stateCard('No recorded events','Earlier transitions were not recorded.'));
     if(more){const next=action('Load older events',async()=>{next.disabled=true;try{const page=await get('/api/console/reservation-history?before='+events.at(-1).ID,signal);if(signal.aborted)return;events.push(...page.items);more=page.has_more;draw()}catch{next.textContent='Load failed · Retry';next.disabled=false}});lifecycle.append(next)}};
    draw();return;
   }
   if(!kind){toolbar.freshness.update('unavailable');body.replaceChildren(stateCard('Unavailable','No operation permissions.'));return}
   const query=new URLSearchParams({kind});if(state)query.set('state',state);if(customer)query.set('customer',customer);if(after)query.set('after',after);if(search)query.set('q',search);
   if(kind==='notification'&&readFilter!=='all')query.set('read',readFilter);
   let data=await get((kind==='notification'?'/api/console/notifications?':'/api/recovery/operations?')+query,signal);
   if(kind==='notification')data={...data,items:(data.items||[]).map(x=>({...x,Kind:'notification',ID:x.ID,State:x.State,Read:x.Read}))};
   let overview=null;if(canReadNotifications(permissions)){try{overview=await get('/api/recovery/overview',signal)}catch{}}
   if(signal.aborted)return;toolbar.freshness.update('fresh');body.replaceChildren();
   if(tab==='notifications')body.append(el('p','Read state is personal. Delivery state is separate.','muted'));
   if(canReadNotifications(permissions)&&tab!=='notifications'){
    statusBar=CompactStatusBar([['pending','Pending','pending'],['processing','Processing','processing'],['failed','Failed','failed'],['reconciliation_required','Needs reconciliation','recovery']].map(([key,label,tone])=>({label,tone,value:overview?.[key]})));
    tabs.querySelector('.ops-status-slot')?.append(statusBar.element);
   }
   const kinds=available.filter(k=>tab==='recovery'?['checkout','manual','free_key','renewal'].includes(k):tab==='notifications'?k==='notification':true);
   const states=['','pending','reserved','working','unknown','recovery','failed','completed','complete','approved','rejected','refunded','uncertain','confirmed','observed','released','paused','manual_review'];
   const input=el('input');input.type='search';input.placeholder='Search operations';input.value=search;input.setAttribute('aria-label','Search operations');
   const runSearch=()=>{search=input.value.trim().toLowerCase();reset();load()};
   const filters=()=>{
    const {d,body:fields}=dialog('Operation filters'),form=el('form','','vpn-form');
    let nextKind=kind,nextState=state,nextRead=readFilter;
    form.append(select('Operation type',kinds.map(k=>[k,label(k)]),kind,v=>nextKind=v),
     select('Native state',states.map(s=>[s,s?label(s):'All states']),state,v=>nextState=v));
    const cust=el('input');cust.type='text';cust.inputMode='numeric';cust.value=customer;
    const cl=el('label','Customer ID');cl.append(cust);form.append(cl);
    if(tab==='notifications')form.append(select('Read state',[['all','All'],['unread','Unread'],['read','Read']],readFilter,v=>nextRead=v));
    const apply=button('Apply filters',{variant:'primary'});apply.type='submit';form.append(apply);fields.append(form);
    cust.oninput=()=>cust.setCustomValidity('');
    form.onsubmit=e=>{e.preventDefault();if(cust.value&&!/^[1-9][0-9]*$/.test(cust.value)){cust.setCustomValidity('Enter a positive numeric ID');cust.reportValidity();return}
     kind=nextKind;state=nextState;customer=cust.value;readFilter=nextRead;reset();d.close();load()};
   };
   FilterToolbar({search:input,onSearch:runSearch,onFilter:filters,titleBar:head});
   if(stack.length||data.has_more)body.append(CompactActionBar(el('span','Page '+(stack.length+1),'muted')));
   const items=data.items||[];
   if(items.length)renderRows(items,operationCard);else body.append(stateCard('No records','No matching operations on this page.'));
   const pager=el('div','','ops-pager');
   const prev=action('Previous',()=>{after=stack.pop()||0;load()});prev.disabled=!stack.length;
   const next=action('Next',()=>{stack.push(after);after=data.items.at(-1).ID;load()});next.disabled=!data.has_more;
   if(stack.length||data.has_more){pager.append(prev,next);body.append(pager)}
  }catch{if(!signal.aborted){toolbar.freshness.update('unavailable');body.replaceChildren(stateCard('Unavailable','Check permissions or refresh the workspace.'))}}
 }
 load();if(pendingOperation){const item=pendingOperation;pendingOperation=null;openItem(item)}return ()=>{disposed=true;controller?.abort();statusBar?.dispose();toolbar.dispose();for(const d of document.querySelectorAll('.ops-drawer[open]'))d.close()};
}

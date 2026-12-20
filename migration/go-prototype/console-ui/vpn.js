import {resultCredentials,resultQR} from './result-credentials.js';
import {clientUsage,clientExpiry,quotaState,clientCardMetrics,catalogSummary,dataSize} from './panel-client-display.js';
import {InboundCapacity,expireInboundCapacity,inboundCapacityState} from './panel-inbound-capacity.js';
import {PanelCapacitySummary} from './panel-capacity-summary.js';
import {PanelMonitorView} from './panel-monitor-view.js';
import {cardSurface,cardHeader,cardBody,cardFooter,cardMetadata,cardStatus,CompactFacts,recordHeaderIcon,recordTiles,recordActionGrid,recordQuickAction} from './compact-card.js';
import {request} from './api.js';
import {detailTile,detailGrid} from './detail-tiles.js';
import {element as el,confirmDialog,stateCard} from './components.js';
import {button} from './buttons.js';
import {presentVerification} from './security-dialog.js';
import {capacityBar} from './charts.js';
import {monitorSeries,hasCoverage} from './monitor-series.js';
import {SpectrumArea} from './spectrum-chart.js';
import {PageToolbar,ViewSwitcher,CompactActionBar,FilterToolbar,OverflowMenu,ManagementButton} from './management-ui.js';
import {countries} from './country-catalog.js';

// Navigation preferences contain only catalog identifiers and display choices.
const filters={groups:{view:'cards'},panels:{view:'cards'},inbounds:{group:'',panel:''},clients:{group:'',panel:'',inbound:'',search:'',status:'',offset:0,view:'cards'}};
const fmt=n=>typeof n==='number'&&Number.isFinite(n)?new Intl.NumberFormat().format(n):'Unavailable';
const gb=n=>typeof n==='number'&&n>=0?fmt(Math.round(n/1024**3*10)/10)+' GB':'Unavailable';
const date=n=>typeof n==='number'&&n>0?new Date(n).toLocaleString():'Unavailable';
 const badge=(text,state='neutral')=>{const b=cardStatus(text,state);b.classList.add('vpn-badge');b.dataset.state=state==='neutral'&&['full','paused','draining','maintenance','expired','disabled','temporarily_unavailable'].includes(text)?'warning':state;return b};
const action=(label,fn,variant='secondary')=>{const b=button(label,{variant});b.onclick=fn;return b};
const options=(items,value,onChange)=>{const s=el('select');for(const [id,label] of items){const o=el('option',label);o.value=String(id);s.append(o)}s.value=String(value);s.onchange=()=>onChange(s.value);return s};
const labeled=(label,control)=>{const l=el('label',label);l.append(control);return l};
const message=(root,text)=>{root.replaceChildren(stateCard('Unavailable',text))};
let dialogSequence=0;

export function openPanelManagement(panel,session,trigger,revalidate,initialTab=0){
 return mountVPN(document.createElement('div'),'panel-management',session,document.createElement('div'),revalidate,{panel,trigger,initialTab});
}
export function openPanelInbounds(id){
 location.hash='panel/'+id+'/inbounds';
}
export function mountPanelRecords(root,page,id,session,revalidate,inbound=''){
 return mountVPN(root,page,session,document.createElement('div'),revalidate,null,{id,inbound});
}
export function mountVPN(root,page,session,titleBar,revalidate,management=null,embedded=null){
 const f=embedded?{panel:String(embedded.id),inbound:String(embedded.inbound||''),search:'',status:'',offset:0,view:'cards'}:filters[page]||filters.panels,permissions=session.permissions;let controller=null,disposed=false,issueAction=null;
 const status=el('p','','vpn-status');status.setAttribute('role','status');
 const body=el('div','','vpn-body');root.append(status,body);
 const get=(path,signal=controller?.signal)=>request(path,{signal,timeout:30000});
 const post=(path,values)=>request(path,{method:'POST',body:values,csrf:session.csrf,timeout:45000});
 const nav=(target,values={})=>{Object.assign(filters[target],values);if(location.hash==='#'+target)reload();else location.hash=target};
 const failure=e=>e.status===401||e.status===403?'Access denied or session expired. Sign in again or verify permissions.':e.status===409?'The record changed or has dependencies. Refresh before trying again.':e.status>=500?'Service unavailable. Check the current state before retrying.':'Request could not be completed. Check the current state before retrying.';
 function verify(){
  return new Promise(resolve=>{
   const {d,content}=drawer('Verify your session'),form=el('form','','vpn-form'),password=el('input'),factor=el('input'),error=el('p','','vpn-form-error');
   password.type='password';password.autocomplete='current-password';password.required=true;
   factor.autocomplete='one-time-code';const submit=button('Verify',{variant:'primary'});submit.type='submit';
   form.append(labeled('Password',password),labeled('Authenticator or recovery code if enabled',factor),error,submit);content.append(form);presentVerification(d,form,error,submit);
   let verified=false;
   d.addEventListener('close',()=>{password.value='';factor.value='';resolve(verified)},{once:true});
   form.onsubmit=async e=>{
    e.preventDefault();if(submit.disabled||!form.reportValidity())return;submit.disabled=true;
    try{await post('/api/security/reauthenticate',{password:password.value,factor:factor.value});
     const current=await request('/api/console/session');session.csrf=current.csrf;verified=true;d.close();
    }catch{error.textContent='Verification failed. Try again.';password.value='';factor.value=''}
    finally{submit.disabled=false}
   };
  });
 }
 function drawer(title){
  const d=el('dialog','','drawer vpn-drawer'),h=el('h2',title),content=el('div','','vpn-drawer-content'),close=action('Close',()=>d.close());
  h.id='vpn-dialog-'+(++dialogSequence);d.setAttribute('aria-labelledby',h.id);d.append(h,content,close);document.body.append(d);
  d.addEventListener('close',()=>{content.replaceChildren();d.remove()},{once:true});d.showModal();return {d,content};
 }
 function form(title,fields,submit,{confirm='',description=''}={}){
  const {d,content}=drawer(title),form=el('form','','vpn-form'),error=el('p','','vpn-form-error');error.setAttribute('role','alert');
  const inputs={};for(const field of fields){
   const {key,label,type='text',value='',choices,required=false,min,max,placeholder}=field;
   const input=type==='country'?el('select'):choices?options(choices,value,()=>{}):el('input');
   if(type==='country'){
    const search=el('input');search.type='search';search.placeholder='Search country or code';
    const fill=(query,selected)=>{
     const term=query.trim().toLocaleLowerCase();input.replaceChildren();
     const blank=el('option','Select country');blank.value='';input.append(blank);
     const matches=countries.filter(c=>(c.name+' '+c.code).toLocaleLowerCase().includes(term));
     if(selected&&!countries.some(c=>c.code===selected)&&!term)matches.push({code:selected,name:'Existing code'});
     for(const c of matches){const option=el('option',c.name+' ('+c.code+')');option.value=c.code;input.append(option)}
     input.value=matches.some(c=>c.code===selected)?selected:'';
    };
    fill('',String(value??''));search.oninput=()=>fill(search.value,input.value);
    form.append(labeled('Search countries',search));
   }else if(!choices){input.type=type;input.value=String(value??'');if(min!=null)input.min=String(min);if(max!=null)input.max=String(max);if(placeholder)input.placeholder=placeholder}
   input.name=key;input.required=required;if(type==='password')input.autocomplete='new-password';
   inputs[key]=input;form.append(labeled(label,input));
  }
  const save=button('Save',{variant:'primary'});save.type='submit';form.append(error,save);content.append(form);
  let busy=false;form.onsubmit=async e=>{
   e.preventDefault();if(busy||!form.reportValidity())return;
   busy=true;save.disabled=true;error.textContent='';
   try{
    const values=Object.fromEntries(Object.entries(inputs).map(([k,v])=>[k,v.value]));
    if(confirm&&!await confirmDialog(confirm,description))return;
    await submit(values);d.close();reload();
   }catch(e){error.textContent=failure(e);if(inputs.credential)inputs.credential.value=''}
   finally{busy=false;save.disabled=false}
  };return {d,form,inputs};
 }
 function change(label,path,values,description=label){
  const {content,d}=drawer(label);content.append(el('p',description),action('Confirm',async()=>{
   if(!await confirmDialog(label,description))return;
   if(path.startsWith('/api/health/')&&!await verify())return;
   const b=content.querySelector('button');if(b.disabled)return;b.disabled=true;
   try{await post(path,values);d.close();reload()}catch(e){content.append(el('p',failure(e),'vpn-form-error'))}finally{b.disabled=false}
  },'primary'));
 }
 function records(items,columns,renderActions,view='cards'){
  if(view==='list'&&items.length){
   const wrap=el('div','','vpn-table-wrap'),table=el('table','','vpn-table'),head=el('thead'),header=el('tr');
   for(const [label] of columns){const th=el('th',label);th.scope='col';header.append(th)}
   const th=el('th','Actions');th.scope='col';header.append(th);head.append(header);table.append(head);
   const rows=el('tbody');
   for(const item of items){
    const row=el('tr');
    for(const [label,read] of columns){const cell=el('td'),v=read(item);cell.dataset.label=label;cell.append(v instanceof Node?v:document.createTextNode(String(v??'Unavailable')));row.append(cell)}
    const cell=el('td'),actions=el('div','','vpn-actions');cell.dataset.label='Actions';renderActions(item,actions);cell.append(actions);row.append(cell);rows.append(row);
   }
   table.append(rows);wrap.append(table);return wrap;
  }
  const wrap=el('div','',view==='list'?'vpn-records vpn-list':'vpn-records vpn-cards');
  if(!items.length){wrap.append(stateCard('No records','No matching records are available.'));return wrap}
  for(const item of items){
   const row=cardSurface(el('article','','vpn-record compact-record'));const facts=[];
   for(const [index,[label,read]] of columns.entries()){
    const v=read(item);
    if(index===0){const h=cardHeader();h.append(v instanceof Node?v:el('strong',String(v??'Unavailable'),'compact-record-title'));row.append(h)}
    else if(v instanceof Node){row.append(v)}
    else facts.push(label+' · '+String(v??'Unavailable'));
   }
   row.append(CompactFacts(facts));const actions=el('div','','vpn-actions');renderActions(item,actions);row.append(actions);wrap.append(row);
  }return wrap;
 }
 const toolbar=()=>{const bar=CompactActionBar();bar.classList.add('vpn-toolbar');body.append(bar);return bar};
 const viewSwitch=bar=>bar.append(ViewSwitcher(f.view,v=>{f.view=v;reload()}),status);
 // Bound background reads; obsolete page requests are aborted with the page.
 function queueReads(items,read){
  const signal=controller.signal;let index=0;
  const worker=async()=>{while(!signal.aborted&&index<items.length){const item=items[index++];try{await read(item,signal)}catch{}}};
  for(let i=0;i<Math.min(4,items.length);i++)worker();
 }
 const primary=page==='groups'?{label:'Add group',onClick:()=>groupForm()}:page==='panels'?{label:'Add panel',onClick:()=>panelForm()}:null;
 const pageToolbar=management||embedded?{dispose(){},freshness:{update(){}}}:PageToolbar(titleBar,{onRefresh:()=>reload(),primary});
 if(!embedded&&page==='clients'&&permissions.keys&&permissions.customers){
  issueAction=ManagementButton('Issue key',{icon:'add',variant:'primary',onClick:async()=>{
   try{const data=await get('/api/server-groups');if(await verify())issueForm((data.groups||[]).filter(g=>g.status==='active'))}
   catch(e){status.textContent=failure(e)}
  }});pageToolbar.actions.append(issueAction);
 }

 function groupForm(g){
  const fields=[{key:'stable_id',label:'Stable identifier',value:g?.stable_id,required:true},{key:'display_name',label:'Display name',value:g?.display_name,required:true},{key:'country_code',label:'Country',type:'country',value:g?.country_code,required:true},{key:'priority',label:'Priority',type:'number',value:g?.priority??1000,min:0,max:1000000,required:true},{key:'status',label:'Status',value:g?.status||'active',choices:[['active','Active'],['paused','Paused']]}];
  form(g?'Edit group':'Add group',fields,async v=>post(g?'/api/server-groups/'+g.id+'/edit':'/api/server-groups',v),{confirm:g?'Confirm group changes?':'',description:'Existing keys stay on their original panels.'});
 }
 function groupDetails(g,panels){
  const {d,content}=drawer(g.display_name);content.append(badge(g.status,g.status==='active'?'success':'warning'));
  const summary=el('div','','vpn-detail-block');content.append(el('h3','Group capacity'),summary);
  get('/api/server-groups/'+g.id+'/allocation-capacity').then(v=>{if(d.open)summary.replaceChildren(el('p',v.fresh?fmt(v.existing_clients)+' existing · '+fmt(v.pending_reservations)+' reserved · '+fmt(v.available_capacity)+' available':'Capacity temporarily unavailable'),badge(v.state))}).catch(()=>{if(d.open)summary.textContent='Capacity unavailable'});
  content.append(action('Allocation preview',async()=>{
   try{const v=await get('/api/server-groups/'+g.id+'/allocation/preview');if(d.open)summary.append(el('p',v.candidate?'Advisory target: panel '+v.candidate.panel_id+' · inbound '+v.candidate.inbound_id:'No eligible target · '+v.state))}
   catch(e){if(d.open)summary.append(el('p',failure(e),'vpn-form-error'))}
  }));
  content.append(el('h3','Panel assignment'));
  const assigned=new Set((g.panels||[]).map(p=>p.id));
  for(const p of panels){const line=el('div','','vpn-inline');line.append(el('span',p.name),action(assigned.has(p.id)?'Remove':'Assign',()=>change(assigned.has(p.id)?'Remove assignment?':'Assign panel?','/api/panels/'+p.id+'/group',{group_id:assigned.has(p.id)?0:g.id},'Changes future allocation only. Existing keys stay in place.')));content.append(line)}
 }
 function panelForm(p){
  const fields=[{key:'name',label:'Panel name',value:p?.name,required:true},{key:'management_url',label:'Management URL',type:'url',value:p?.management_url,required:true},{key:'vpn_host',label:'Customer VPN host',value:p?.vpn_host,required:true},{key:'auth_method',label:'Authentication',value:p?.auth_method||'session',choices:[['session','Username / password'],['bearer','Bearer token']]},{key:'username',label:'Username',value:p?.username},{key:'private_cidr',label:'Allowed private CIDR',value:p?.private_cidr},{key:'credential',label:p?'New credential (leave blank to keep)':'Password or token',type:'password',required:!p}];
  form(p?'Edit panel':'Add panel',fields,async v=>{if(v.auth_method==='bearer')v.username='';if(p)v.revision=p.revision;await post(p?'/api/panels/'+p.id+'/edit':'/api/panels',v)},{confirm:'Confirm panel configuration?',description:'Management URL and customer VPN host are stored separately.'});
 }
 function panelDetails(p,trigger=document.activeElement,initialTab=0){
  const previous=trigger, d=el('dialog','','panel-management-dialog'),id='panel-management-'+(++dialogSequence);
  const header=el('div','','panel-management-header'),title=el('h2',p.name);title.id=id;d.setAttribute('aria-labelledby',id);
  const heading=el('div','','panel-management-heading'),identity=el('div','','panel-management-identity'),close=action('Close',()=>d.close(),'ghost');
  close.setAttribute('aria-label','Close panel management');heading.append(title,identity);header.append(heading,close);
  const tabs=el('div','','panel-management-tabs');tabs.setAttribute('role','tablist');tabs.setAttribute('aria-label','Panel management');
  const main=el('div','','panel-management-main'),footer=el('div','','panel-management-footer');
  const names=['Overview','Configuration','Allocation','Safety'],panels=[],buttons=[];
  let active=0,stopMonitor=null,monitorRoot=null,ready=false;
  function activate(index,focus=false){
   if(index!==active&&stopMonitor){stopMonitor();stopMonitor=null}
   active=index;
   buttons.forEach((b,i)=>{b.setAttribute('aria-selected',String(i===index));b.tabIndex=i===index?0:-1;panels[i].hidden=i!==index});
   if(index===0&&ready&&monitorRoot&&!stopMonitor&&permissions.monitoring)
    stopMonitor=PanelMonitorView(monitorRoot,p.id,{name:p.name,onDenied:()=>{d.close();revalidate()}});
   if(focus)buttons[index].focus();
  }
  names.forEach((name,i)=>{
   const b=el('button',name),section=el('section','','panel-management-tabpanel');
   b.type='button';b.id=id+'-tab-'+i;b.setAttribute('role','tab');b.setAttribute('aria-controls',id+'-panel-'+i);
   section.id=id+'-panel-'+i;section.setAttribute('role','tabpanel');section.setAttribute('aria-labelledby',b.id);section.tabIndex=0;
   b.onclick=()=>activate(i);b.onkeydown=e=>{
    let next;if(e.key==='ArrowRight')next=(i+1)%names.length;else if(e.key==='ArrowLeft')next=(i+names.length-1)%names.length;
    else if(e.key==='Home')next=0;else if(e.key==='End')next=names.length-1;else return;
    e.preventDefault();activate(next,true);
   };
   tabs.append(b);main.append(section);buttons.push(b);panels.push(section);
  });
  panels[0].append(el('p','Loading panel controls…','muted'));
  const closeBottom=action('Close',()=>d.close(),'secondary'),manage=action('Manage configuration',()=>activate(1,true),'primary');
  manage.disabled=true;footer.append(closeBottom,manage);d.append(header,tabs,main,footer);document.body.append(d);
  d.addEventListener('close',()=>{
   stopMonitor?.();d.remove();
   const label=previous?.getAttribute('aria-label'),text=previous?.textContent?.trim();
   let observer,timer;
   const cleanupFocus=()=>{observer?.disconnect();clearTimeout(timer);document.removeEventListener('pointerdown',cleanupFocus,true);document.removeEventListener('keydown',cleanupFocus,true)};
   const restore=()=>{
    if(document.querySelector('dialog[open]'))return;
    const card=document.querySelector('.vpn-panel-card[data-panel-id="'+p.id+'"]');
    const candidates=card?[...card.querySelectorAll('button')]:[];
    const match=previous?.isConnected?previous:candidates.find(b=>label?b.getAttribute('aria-label')===label:b.textContent.trim()===text);
    if(match&&(document.activeElement===document.body||document.activeElement===previous||!document.activeElement?.isConnected))match.focus({preventScroll:true});
   };
   // Session revalidation can rebuild the underlying list immediately after close.
   observer=new MutationObserver(restore);observer.observe(document.body,{childList:true,subtree:true});
   document.addEventListener('pointerdown',cleanupFocus,true);document.addEventListener('keydown',cleanupFocus,true);
   timer=setTimeout(cleanupFocus,1500);setTimeout(restore,0);
  },{once:true});
  d.addEventListener('keydown',e=>{if(e.key==='Escape'&&!e.defaultPrevented){e.preventDefault();e.stopPropagation();d.close()}});
  activate(initialTab);d.showModal();buttons[initialTab].focus({preventScroll:true});d.scrollTop=0;
  Promise.all([get('/api/panels/'+p.id),get('/api/panels/'+p.id+'/allocation-status'),get('/api/panels/'+p.id+'/capacity-alert-settings'),get('/api/panels/'+p.id+'/group'),
   permissions.monitoring?get('/api/health/'+p.id).catch(()=>null):Promise.resolve(null)]).then(([config,allocation,alerts,group,health])=>{
   if(!d.open)return;
   identity.replaceChildren(badge(p.enabled?'Configured enabled':'Configured disabled',p.enabled?'neutral':'warning'),
    el('span','Group: '+(group.stable_id||'Unassigned'),'muted'));
   if(health?.Fresh&&health.Latest?.API)identity.append(badge(health.Latest.API,health.Latest.API==='reachable'?'success':'warning'));
   else identity.append(badge('Health unknown','neutral'));
   const overview=panels[0],summary=PanelCapacitySummary(allocation.capacity);
   monitorRoot=el('div');
   const details=el('section','','panel-management-details');details.append(el('h3','Allocation and connection'),
    el('p','Allocation mode: '+(allocation.mode||'Unknown')),el('p','Health: '+(allocation.health||'Unknown')),
    el('p','Availability: '+(allocation.availability||'Unknown')));
   overview.replaceChildren(summary,monitorRoot,details);
   if(!permissions.monitoring)monitorRoot.append(el('p','Monitoring unavailable for this account.','muted'));
   const configActions=el('div','','vpn-actions'),allocationActions=el('div','','vpn-actions'),safetyActions=el('div','','vpn-actions');
   configActions.append(action('Edit configuration',()=>panelForm({...config.panel,...config})),
    action('Test connection',()=>testPanel(p.id,panels[1])),action('Synchronization',()=>syncDetails(p.id)));
   panels[1].append(el('h3','Panel configuration'),configActions);
   allocationActions.append(action('Allocation mode',()=>form('Allocation mode',[{key:'mode',label:'Mode',value:allocation.mode,choices:[['active','Active'],['draining','Draining'],['maintenance','Maintenance']]}],v=>post('/api/panels/'+p.id+'/allocation-mode',v),{confirm:'Change allocation mode?',description:'Existing keys are not moved or disabled.'})),
    action('Capacity & warnings',()=>capacityForm(p.id,allocation.capacity,alerts[0])),
    action('Warning settings',()=>warningForm(p.id,alerts.find(a=>a.inbound_id===0))),action('Priority',()=>priorityForm(p.id,null,allocation.priority)));
   panels[2].append(el('h3','Allocation controls'),allocationActions);
   safetyActions.append(action(p.enabled?'Disable panel':'Enable panel',()=>change('Change panel availability?','/api/panels/'+p.id+'/'+(p.enabled?'disable':'enable'),{},'Existing remote clients are not deleted.')),
    action('Remove panel',()=>change('Remove panel?','/api/panels/'+p.id+'/remove',{confirm:'remove'},'Removal is blocked when dependent records exist.'),'danger'));
   if(health)safetyActions.append(action(health.PanelStop?'Release panel stop':'Emergency Stop',()=>change(health.PanelStop?'Release stop?':'Stop panel operations?','/api/health/'+p.id+'/'+(health.PanelStop?'release':'stop'),{revision:health.StopRevision,confirm:(health.PanelStop?'RELEASE ':'STOP ')+p.id,reason:'Operator changed panel emergency stop'},'Requires recent password verification. Existing in-flight operations may need reconciliation.')));
   panels[3].append(el('h3','Safety controls'),safetyActions);ready=true;manage.disabled=false;activate(active);
  }).catch(e=>{if(d.open)panels[0].replaceChildren(stateCard('Unavailable',failure(e)))});
  return d;
 }
 async function testPanel(id,content){
  const b=action('Test connection',()=>{});content.append(b);b.disabled=true;
  try{const v=await post('/api/panels/'+id+'/test',{});content.append(el('p','Connection verified · '+fmt(v.inbounds)+' inbounds','muted'))}catch(e){content.append(el('p',failure(e),'vpn-form-error'))}finally{b.remove()}
 }
 function capacityForm(id,cap,alert,inbound){
  const base='/api/panels/'+id+(inbound?'/inbounds/'+inbound:'');
  const current=inbound?cap?.inbounds?.find(i=>i.inbound_id===inbound):cap;
  form('Capacity limit',[{key:'max_clients',label:'Maximum clients',type:'number',value:inbound?current?.max_clients:cap?.max_panel_clients,min:1,required:true}],v=>post(base+'/capacity',v),{confirm:'Change capacity limit?',description:'Existing clients are retained.'});
  // Warning settings are independent of the capacity limit.
 }
 function warningForm(id,alert,inbound){
  const base='/api/panels/'+id+(inbound?'/inbounds/'+inbound:'');
  form('Capacity warning',[{key:'warning_clients',label:'Warning at clients',type:'number',value:alert?.warning_clients??'',min:1,required:true},{key:'cooldown_seconds',label:'Cooldown seconds',type:'number',value:alert?.cooldown_seconds??900,min:60,max:86400,required:true}],v=>post(base+'/capacity-alert-settings',v),{confirm:'Change warning settings?'});
 }
 function priorityForm(id,inbound,priority){
  form('Allocation priority',[{key:'priority',label:'Priority (lower first)',type:'number',min:0,max:1000000,value:priority??1000,required:true}],v=>post('/api/panels/'+id+(inbound?'/inbounds/'+inbound:'')+'/allocation-priority',v),{confirm:'Change priority?',description:'Only future eligible allocations are affected.'});
 }
 function syncDetails(id){
  const {d,content}=drawer('Panel synchronization');content.append(el('p','Loading…','muted'));
  Promise.all([get('/api/panels/'+id+'/sync-status'),get('/api/panels/'+id+'/sync-history')]).then(([s,h])=>{
   if(!d.open)return;content.replaceChildren(el('p',s.evidence?.fresh?'Fresh evidence':'Stale or unavailable'),el('p','Open conflicts: '+fmt(s.open_conflict_count)));
   content.append(action('Run sync',()=>change('Run synchronization?','/api/panels/'+id+'/sync',{},'Review the result in synchronization history.')));
   for(const row of h.history||[])content.append(el('p',row.status+' · '+row.started_at,'muted'));
  }).catch(e=>{if(d.open)content.replaceChildren(stateCard('Unavailable',failure(e)))});
 }
 function inboundDetails(panel,inbound,cap,status){
  const {d,content}=drawer(inbound.remark||'Inbound #'+inbound.id);
  const row=cap?.inbounds?.find(i=>i.inbound_id===inbound.id),control=status?.inbounds?.find(i=>i.inbound_id===inbound.id);
  content.append(el('p',inbound.protocol+' · port '+inbound.port),el('p',control?.availability||'Allocation status unavailable'));
  if(row&&cap.fresh)content.append(capacityBar(row.actual_clients,row.reserved_clients,row.max_clients));
  const base='/api/panels/'+panel+'/inbounds/'+inbound.id;
  content.append(action('HCM allocation control',()=>change('Change HCM allocation?',base+'/allocation-control',{accept_new:control?.accept_new?'0':'1'},'This does not change the remote inbound.')),
   action('Priority',()=>priorityForm(panel,inbound.id,control?.priority)),action('Capacity',()=>capacityForm(panel,cap,null,inbound.id)),action('Warning',async()=>{
    try{const alerts=await get('/api/panels/'+panel+'/capacity-alert-settings');warningForm(panel,alerts.find(a=>a.inbound_id===inbound.id),inbound.id)}catch(e){content.append(el('p',failure(e),'vpn-form-error'))}
   }),action('Clients',()=>embedded?location.hash='panel/'+panel+'/clients/'+inbound.id:nav('clients',{group:'',panel:String(panel),inbound:String(inbound.id),offset:0})));
  content.append(action('Group allocation preview',async()=>{
   try{const group=await get('/api/panels/'+panel+'/group');if(!group.group_id){content.append(el('p','Panel is unassigned'));return}
    const v=await get('/api/server-groups/'+group.group_id+'/allocation/preview');
    content.append(el('p',v.candidate?'Advisory: panel '+v.candidate.panel_id+' · inbound '+v.candidate.inbound_id:'No eligible target · '+v.state));
   }catch(e){content.append(el('p',failure(e),'vpn-form-error'))}
  }));
  if(!control)content.querySelector('button').disabled=true;
  if(!permissions.keys)for(const b of content.querySelectorAll('button'))if(b.textContent==='Clients')b.disabled=true;
 }
 function clientDetails(c,panel,inbound){
  const {d,content}=drawer(c.name),facts=detailGrid();
  for(const [label,value] of [['Ownership',c.ownership],['Usage',gb(c.used_bytes)+' / '+(c.unlimited_quota?'Unlimited':gb(c.quota_bytes))],['Remaining',gb(c.remaining_bytes)],['Expiry',c.unlimited_validity?'Unlimited':date(c.expiry_ms)],['Devices',fmt(c.device_limit)],['Online',c.online==null?'Unavailable':String(c.online)]])facts.append(detailTile(label,value));
  content.append(badge(c.status,c.status==='active'?'success':'warning'),facts);
  if(c.customer_id)facts.append(detailTile('Customer',(c.customer_name||'Unknown')+' · '+c.customer_id,{wide:true}));
  if(permissions.keys&&permissions.panels&&inbound&&c.name&&['active','expired','disabled'].includes(c.status))
   content.append(action(c.status==='disabled'?'Enable client':'Disable client',()=>clientAvailability(c,panel,inbound),'outline'));
  if(permissions.keys&&permissions.panels&&inbound){
   const path='/api/panels/'+panel+'/clients/'+encodeURIComponent(c.name)+'/credentials';
   content.append(resultCredentials({load:(kind,format)=>post(path,{inbound_id:inbound,kind,format}),verify,qr:async(kind,label,focus)=>{
    const data=await post(path,{inbound_id:inbound,kind,format:'qr'});if(!data.qr)throw Error('Unavailable');resultQR(label,'data:image/png;base64,'+data.qr,focus);
   }}));
  }
 }
 // A fresh server revision binds the confirmation to the current remote client.
 function clientAvailability(c,panel,inbound){
  const operation=c.status==='disabled'?'enable':'disable';
  const {d,content}=drawer(operation==='enable'?'Enable client':'Disable client');
  const message=el('p','Loading verified client state…','vpn-context');message.setAttribute('role','status');
  const confirm=action(operation==='enable'?'Enable':'Disable',async()=>{
   if(confirm.disabled)return;confirm.disabled=true;
   try{
    if(!await confirmDialog('Confirm '+operation+' client','This changes VPN access for this client. Existing sessions may remain open.')){confirm.disabled=false;return}
    if(!await verify()){confirm.disabled=false;return}
    const path='/api/panels/'+panel+'/clients/'+encodeURIComponent(c.name);
    await post(path+'/'+operation,{inbound_id:inbound,revision});
    const after=await get(path);
    if(after.enabled!==(operation==='enable'))throw Error('Unverified result');
    d.close();reload();
   }catch{message.textContent='Outcome could not be verified. Close and refresh the client before retrying.'}
  },'outline');
  let revision='';confirm.disabled=true;
  content.append(message,confirm);
  get('/api/panels/'+panel+'/clients/'+encodeURIComponent(c.name)).then(v=>{
   if(!d.open)return;
   if(!v.revision||v.inbound_ids?.length!==1||String(v.inbound_ids[0])!==String(inbound)||v.enabled!==(operation==='disable')){
    message.textContent='Client state changed. Refresh before continuing.';return;
   }
   revision=v.revision;message.textContent=c.name+' · Inbound #'+inbound;confirm.disabled=false;
  }).catch(()=>{message.textContent='Verified client state unavailable.'});
 }
 function clientMenuActions(c,panel,inbound){
  const items=[{label:'View details',onClick:()=>clientDetails(c,panel,inbound)}];
  if(permissions.keys&&permissions.panels&&inbound&&c.name&&['active','expired','disabled'].includes(c.status))
   items.push({label:c.status==='disabled'?'Enable client':'Disable client',onClick:()=>clientAvailability(c,panel,inbound)});
  return items;
 }
 function clientFilters(groups,panels){
  const {d,content}=drawer('Client filters');d.classList.add('vpn-filter-sheet');
  let group=f.group,panel=f.panel,inbound=f.inbound,filterStatus=f.status,sequence=0;
  const panelOptions=()=>[['','Select panel'],...panels.filter(p=>!group||groups.find(g=>String(g.id)===group)?.panels?.some(x=>x.id===p.id)).map(p=>[p.id,p.name])];
  const inboundSelect=options([['','Select inbound']],inbound,v=>inbound=v);
  const panelSelect=options(panelOptions(),panel,v=>{panel=v;inbound='';loadInbounds()});
  const fill=(select,items,value)=>{select.replaceChildren();for(const [id,label] of items){const o=el('option',label);o.value=String(id);select.append(o)}select.value=String(value)};
  async function loadInbounds(){
   const ticket=++sequence;fill(inboundSelect,[['','Select inbound']], '');inboundSelect.disabled=true;
   if(!panel)return;
   try{const rows=await get('/api/panels/'+panel+'/inbounds');if(!d.open||ticket!==sequence)return;
    fill(inboundSelect,[['','Select inbound'],...rows.map(i=>[i.id,i.remark||'#'+i.id])],inbound);inboundSelect.disabled=false;
   }catch{if(d.open&&ticket===sequence)content.append(el('p','Inbounds unavailable','vpn-form-error'))}
  }
  const groupSelect=options([['','All groups'],...groups.map(g=>[g.id,g.display_name])],group,v=>{
   group=v;panel='';inbound='';fill(panelSelect,panelOptions(),'');loadInbounds();
  });
  const statusSelect=options([['','All statuses'],...['active','expired','disabled','unknown'].map(v=>[v,v])],filterStatus,v=>filterStatus=v);
  content.append(labeled('Server group',groupSelect),labeled('Panel',panelSelect),labeled('Inbound',inboundSelect),labeled('Status',statusSelect),
   action('Apply filters',()=>{Object.assign(f,{group,panel,inbound,status:filterStatus,offset:0});d.close();reload()},'primary'));
  loadInbounds();
 }
 function clientSearch(groups,panels){
  const search=el('input');search.type='search';search.maxLength=128;search.value=f.search;search.placeholder='Search client name';search.setAttribute('aria-label','Search client name');
  const run=()=>{f.search=search.value.trim();f.offset=0;reload()};

  const bar=FilterToolbar({search,onSearch:run,titleBar,onFilter:()=>clientFilters(groups,panels)});bar.classList.add('vpn-toolbar','vpn-searchbar');body.append(bar);
  if(f.panel){const p=panels.find(p=>String(p.id)===f.panel);bar.append(el('span',(p?.name||'Panel')+(f.inbound?' · Inbound #'+f.inbound:''),'vpn-context'))}
 }
 function scopedUsage(c){
  const data=clientUsage(c),wrap=el('div','','vpn-usage');
  wrap.append(el('span',data.text));
  if(data.percent!=null){
   const track=el('div','','vpn-meter'),fill=el('span');fill.style.width=data.percent+'%';track.append(fill);
   track.setAttribute('role','meter');track.setAttribute('aria-label','Data used');track.setAttribute('aria-valuemin','0');track.setAttribute('aria-valuemax','100');track.setAttribute('aria-valuenow',String(data.percent));track.setAttribute('aria-valuetext',data.text);wrap.append(track);
  }
  return wrap;
 }
 function usageBar(used,quota){
  const size=n=>{
   if(typeof n!=='number'||!Number.isFinite(n)||n<0)return 'Unavailable';
   const units=['B','KiB','MiB','GiB','TiB'];let i=0;
   while(n>=1024&&i<units.length-1){n/=1024;i++}
   return new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n)+' '+units[i];
  };
  const wrap=el('div','','vpn-usage');
  if(typeof used!=='number'||typeof quota!=='number'||quota<=0){wrap.append(el('span',quota===0?'Unlimited':'Usage unavailable','muted'));return wrap}
  const percent=Math.min(100,Math.max(0,used/quota*100));
  const track=el('div','','vpn-meter'),fill=el('span');fill.style.width=percent+'%';track.append(fill);
  track.setAttribute('role','meter');track.setAttribute('aria-label','Data used');track.setAttribute('aria-valuemin','0');track.setAttribute('aria-valuemax','100');track.setAttribute('aria-valuenow',String(Math.round(percent)));
  wrap.append(el('span',size(used)+' / '+size(quota)+' · '+new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(used/quota*100)+'%'),track);return wrap;
 }
 function capacityDisplay(c,fresh){
  const box=el('div','','vpn-capacity');
  if(!fresh||!c){box.append(el('span','Capacity unavailable','muted'));return box}
  const limit=c.max_clients??c.max_panel_clients;
  box.append(el('span',fmt(c.actual_clients)+' clients · '+fmt(c.reserved_clients)+' reserved'),capacityBar(c.actual_clients,c.reserved_clients,limit),
   el('span',fmt(limit)+' max'+(Number.isSafeInteger(c.available_clients)?' · '+fmt(c.available_clients)+' available':''),'vpn-context'));return box;
 }
 function openCard(card,open){
  card.classList.add('vpn-open-card');
  card.addEventListener('click',e=>{if(!e.target.closest('button,summary,details,a,input,select'))open()});
 }
 function cardTitle(label,open){
  const b=action(label,open,'ghost');b.classList.add('vpn-card-title');return b;
 }
 function countryMark(code){
  if(!countries.some(c=>c.code===code))return el('span',code||'','vpn-country-code');
  const flag=el('img','','vpn-flag');flag.src='./flags/'+code.toLowerCase()+'.svg';flag.alt='';flag.width=26;flag.height=18;
  flag.onerror=()=>flag.replaceWith(el('span',code,'vpn-country-code'));return flag;
 }
 function groupMenu(g){
  const menu=OverflowMenu('Actions for '+g.display_name,[
   {label:'Edit',onClick:()=>groupForm(g)},
   {label:g.status==='active'?'Pause':'Resume',onClick:()=>change('Change group status?','/api/server-groups/'+g.id+'/status',{stable_id:g.stable_id,status:g.status==='active'?'paused':'active'},'Existing keys remain unchanged.')},
   ...(Array.isArray(g.panels)&&g.panels.length===0?[{label:'Delete',danger:true,onClick:()=>change('Delete group?','/api/server-groups/'+g.id+'/delete',{confirm:'delete'},'Deletion is rejected when dependent records exist.')}]:[])
  ]);menu.classList.add('vpn-card-menu');return menu;
 }
 function groupCards(groups,panels){
  const grid=el('div','','vpn-group-grid'),slots=new Map();
  if(!groups.length){grid.append(stateCard('No groups','Add a server group to get started.'));return grid}
  for(const g of groups){
   const card=cardSurface(el('article','','vpn-group-card'),{kind:'record'}),head=cardHeader(el('div','','vpn-card-head'));
   const open=()=>groupDetails(g,panels);
   const title=cardTitle(g.display_name,open);title.prepend(countryMark(g.country_code));
   head.append(title,badge(g.status,g.status==='active'?'success':'warning'));recordHeaderIcon(head,'groups');
   const menu=groupMenu(g);
   const count=g.panels?.length??0,sub=el('div','','vpn-group-meta');sub.append(recordTiles(['Panels · '+count,'Priority · '+g.priority]));
   const capacity=cardBody(el('div','','vpn-capacity'));capacity.append(el('span','Loading capacity…','vpn-context'));slots.set(g.id,capacity);
   const actions=recordActionGrid(menu);actions.prepend(recordQuickAction('Details',open,'eye'));
   card.append(head,sub,capacity,actions);openCard(card,open);grid.append(card);
  }
  queueReads(groups,async(g,s)=>{
   const box=slots.get(g.id);try{const v=await get('/api/server-groups/'+g.id+'/allocation-capacity',s);
    if(!v.fresh){box.replaceChildren(el('span',v.state==='paused'?'Capacity paused':'Capacity unavailable','vpn-context'));return}
    box.replaceChildren(el('span',fmt(v.existing_clients)+' clients · '+fmt(v.pending_reservations)+' reserved · '+fmt(v.available_capacity)+' free'),
     capacityBar(v.existing_clients,v.pending_reservations,v.effective_capacity),el('span',v.panels.filter(p=>p.fresh).length+' connected','vpn-context'));
   }catch{box.replaceChildren(el('span','Capacity unavailable','vpn-context'))}
  });return grid;
 }
 function inboundCards(id,inbounds,cap,allocation,compact=false){
  const grid=el('div','','vpn-inbound-grid');
  if(!inbounds.length){grid.append(stateCard('No inbounds','No verified inbounds are available.'));return grid}
  for(const i of inbounds){
   const card=cardSurface(el('article','','vpn-inbound-card'),{kind:'record'}),head=cardHeader(el('div','','vpn-card-head'));
   const c=cap?.inbounds?.find(x=>x.inbound_id===i.id),a=allocation?.inbounds?.find(x=>x.inbound_id===i.id);
   const state=a&&!a.accept_new?'Paused':a?.availability||'Unavailable';
   const open=()=>inboundDetails(id,i,cap,allocation);
   recordHeaderIcon(head,'inbounds');
   if(compact){
    head.append(cardTitle(i.remark||'Inbound #'+i.id,open),badge(i.enable===true?'Enabled':i.enable===false?'Disabled':'Unknown',i.enable===true?'success':'neutral'));
    const meta=recordTiles(['Protocol · '+(i.protocol||'Unavailable'),'Port · '+(i.port||'Unavailable'),
     'Online · '+(i.online_clients==null?'Unavailable':fmt(i.online_clients))]);
    card.append(head,meta,InboundCapacity(cap,i.id,id,i.enable));
   }else{
   head.append(cardTitle(i.remark||'Inbound #'+i.id,open),badge(state,state==='available'?'success':'neutral'));
   card.append(head,el('p',i.protocol+' · Port '+i.port+' · #'+i.id+' · '+(i.enable?'Enabled':'Disabled'),'vpn-context'),capacityDisplay(c,cap?.fresh));
   if(i.online_clients!=null)card.append(el('p',fmt(i.online_clients)+' online','vpn-context'));
   }
   const actions=el('div','','record-action-grid');actions.append(recordQuickAction('Details',open,'eye'));card.append(actions);
   openCard(card,open);grid.append(card);
  }if(compact)expireInboundCapacity(grid,cap);return grid;
 }
 function panelCards(panels,groups,caps){
  const grid=el('div','','vpn-panel-grid'),slots=new Map();
  if(!panels.length){grid.append(stateCard('No panels','Add a panel to get started.'));return grid}
  for(const p of panels){
   const card=cardSurface(el('article','','vpn-panel-card'),{kind:'record'}),head=cardHeader(el('div','','vpn-card-head'));
   card.dataset.panelId=String(p.id);
   const group=groups.find(g=>(g.panels||[]).some(x=>x.id===p.id));
   const connection=badge(p.enabled?'Not verified':'Disabled',p.enabled?'neutral':'warning');
   head.append(cardTitle(p.name,()=>{location.hash='panel/'+p.id}),connection);recordHeaderIcon(head,'panels');
   card.append(head,recordTiles(['Server group · '+(group?.display_name||'Unassigned'),'HCM status · '+(p.enabled?'Enabled':'Disabled')]));
   const c=caps?.panels?.find(x=>x.panel_id===p.id);card.append(capacityDisplay(c,c?.fresh));
   const sync=el('p','Synchronization unavailable','vpn-context'),trends=el('div','','vpn-trends');
   card.append(sync,trends);
   const actions=recordActionGrid(OverflowMenu('Panel actions',[
    {label:'View details',onClick:()=>{location.hash='panel/'+p.id}},
    {label:'Manage',onClick:()=>panelDetails(p,head.querySelector('button'))},
    {label:'Test',onClick:()=>{const {content}=drawer('Connection test');testPanel(p.id,content)}}
   ]));cardFooter(actions);
   card.append(actions);openCard(card,()=>{location.hash='panel/'+p.id});grid.append(card);slots.set(p.id,{connection,sync,trends});
  }
  queueReads(panels,async(p,s)=>{
   const slot=slots.get(p.id);
   const [sync,health,history]=await Promise.all([
    get('/api/panels/'+p.id+'/sync-status',s).catch(()=>null),
    permissions.monitoring?get('/api/health/'+p.id,s).catch(()=>null):null,
    permissions.monitoring?get('/api/health/'+p.id+'/samples',s).catch(()=>[]):[]
   ]);
   if(s.aborted)return;
   if(p.enabled&&health?.Fresh){slot.connection.textContent=health.Latest?.API==='reachable'?'Online':health.Latest?.API||'Unknown';slot.connection.dataset.state=health.Latest?.API==='reachable'?'success':'warning'}
   slot.sync.textContent=sync?.evidence?.observed_at?'Sync '+(sync.evidence.fresh?'fresh':'stale')+' · '+new Date(sync.evidence.observed_at).toLocaleString():'No verified sync';
   const now=Date.now()/1000,series=monitorSeries(history,'2m',now);
   for(const [label,key] of [['CPU','cpu'],['RAM','ram']]){
    const part=el('div','','vpn-trend spectrum-list-trend');
    part.append(el('span',label,'vpn-context'));
    if(hasCoverage(series[key],'2m',now)){
     const open=action(label+' history',()=>{location.hash='panel/'+p.id},'ghost');open.classList.add('spectrum-list-open');
     open.replaceChildren(SpectrumArea([series[key]],{label,unit:'%',start:now-120,end:now}));
     open.setAttribute('aria-label',p.name+' · '+label+' history · Open panel monitoring');
     part.dataset.series=key;part.append(open);
    }else part.append(el('span','Insufficient history','vpn-context'));
    slot.trends.append(part);
   }
  });
  return grid;
 }
 function clientSummary(catalog,panel,inbound){
  const summary=el('div','','client-spectrum-summary'),v=catalogSummary(catalog,panel,inbound);
  if(!v){summary.append(el('span','Client summary unavailable'));return summary}
  for(const [label,key] of [['Clients','total'],['Online','online'],['Offline','offline'],['Unknown','unknown']]){
   const part=el('div','','client-summary-item');part.dataset.state=key;
   part.append(el('strong',fmt(v[key])),el('span',label));summary.append(part)
  }summary.setAttribute('aria-label','Selected inbound client summary before filters');return summary;
 }
 function clientCards(clients,panel,inbound,panelName,scopedInboundName=null){
  const grid=el('div','','vpn-client-grid spectrum-client-grid');
  if(!clients.length){grid.append(stateCard('No matching clients','Change the search or filters.'));return grid}
  for(const c of clients){
   const card=cardSurface(el('article','','vpn-client-card spectrum-client-card'),{kind:'record'});
   const head=el('div','','spectrum-client-head'),name=c.name||'Unnamed client';
   const title=action(name,()=>clientDetails(c,panel,inbound),'ghost');title.classList.add('spectrum-client-name');title.replaceChildren(el('span',name,'spectrum-client-name-text'));title.title=name;title.setAttribute('aria-label','Details for '+name);
   const sub=badge(c.status||'Unknown',c.status==='active'?'success':c.status==='expired'?'warning':'neutral');
   sub.title='Subscription status';sub.setAttribute('aria-label','Subscription: '+sub.textContent);
   const connection=el('span',c.online==='online'?'Online':c.online==='offline'?'Offline':'Unknown','client-connection');
   connection.dataset.state=c.online==='online'?'online':c.online==='offline'?'offline':'unknown';
   connection.setAttribute('aria-label','Connection: '+connection.textContent);
   const items=clientMenuActions(c,panel,inbound);
   const menu=OverflowMenu('Actions for '+name,items);
   head.append(title,sub,connection);recordHeaderIcon(head,'clients');
   const meta=el('div','','spectrum-client-meta');
   meta.append(recordTiles(['Inbound · '+(scopedInboundName||panelName+' · Inbound #'+inbound),'Expiry · '+clientExpiry(c)]));
   const m=clientCardMetrics(c),usage=el('div','','spectrum-client-usage'),line=el('div','','spectrum-client-usage-line');
   const total=m.unlimited?'Unlimited data':m.used!=null&&m.quota>0?dataSize(m.used)+' / '+dataSize(m.quota):'Usage unavailable';
   line.append(el('span',total),el('span',m.unlimited?'Unlimited':m.remaining==null?'Remaining unavailable':dataSize(m.remaining)+' left'));usage.append(line);
   if(m.percent!=null){
    const track=el('div','','spectrum-usage-track'),fill=el('span');track.dataset.level=m.level;fill.style.width=m.percent+'%';track.append(fill);
    track.setAttribute('role','meter');track.setAttribute('aria-label','Data used');track.setAttribute('aria-valuemin','0');track.setAttribute('aria-valuemax','100');track.setAttribute('aria-valuenow',String(m.percent));track.setAttribute('aria-valuetext',clientUsage(c).text);usage.append(track)
   }
   card.append(head,meta,usage);if(quotaState(c))card.append(badge(quotaState(c),'warning'));
   card.append(recordActionGrid(menu));
   grid.append(card)
  }return grid;
 }
 function panelClientList(clients,panel,inbound,inboundName){
  if(!clients.length)return stateCard('No records','No matching clients are available.');
  const wrap=el('div','','vpn-table-wrap panel-client-table-wrap'),table=el('table','','vpn-table panel-client-table');
  const cols=el('colgroup');for(const name of ['name','inbound','subscription','connection','usage','expiry','actions']){const col=el('col');col.className='col-'+name;cols.append(col)}table.append(cols);
  const head=el('thead'),hr=el('tr');for(const label of ['Client','Inbound','Subscription','Connection','Usage','Expiry','Actions']){const th=el('th',label);th.scope='col';hr.append(th)}head.append(hr);table.append(head);
  const body=el('tbody');
  for(const c of clients){
   const row=el('tr'),name=c.name||'Unnamed client',title=action(name,()=>clientDetails(c,panel,inbound),'ghost');
   title.classList.add('panel-client-name');title.title=name;title.setAttribute('aria-label','Details for '+name);
   const menu=OverflowMenu('Actions for '+name,clientMenuActions(c,panel,inbound));
   const sub=badge(c.status||'Unknown',c.status==='active'?'success':'neutral');
   const connection=badge(c.online==='online'?'Online':c.online==='offline'?'Offline':'Unavailable',c.online==='online'?'success':'neutral');
   for(const value of [title,inboundName,sub,connection,scopedUsage(c),clientExpiry(c),menu]){
    const td=el('td');td.append(value instanceof Node?value:document.createTextNode(String(value)));row.append(td)
   }body.append(row)
  }table.append(body);wrap.append(table);return wrap;
 }
 function issueForm(groups){
  if(!groups.length){status.textContent='No active server groups available';return}
  const nonce=crypto.randomUUID();
  form('Issue key',[{key:'user_id',label:'Telegram ID',type:'number',min:1,required:true},{key:'name',label:'Customer name if new',required:true},{key:'group_id',label:'Server group',value:groups[0]?.id,choices:groups.filter(g=>g.status==='active').map(g=>[g.id,g.display_name]),required:true},{key:'plan_id',label:'Plan ID (0 for custom)',type:'number',value:0,min:0,required:true},{key:'plan_name',label:'Custom plan name'},{key:'quota_gb',label:'Custom quota GB',type:'number',min:1},{key:'validity_days',label:'Custom validity days',type:'number',min:1},{key:'device_limit',label:'Custom device limit',type:'number',min:1},{key:'price_mmk',label:'Custom price MMK',type:'number',value:0,min:0},{key:'charge_mode',label:'Charge',value:'free',choices:[['free','Free'],['wallet','Wallet charge']]}],async v=>{
   v.nonce=nonce;const quote=await post('/api/finance/manual-issues/preview',v);
   if(!await confirmDialog('Confirm key issuance?','Recipient '+quote.quote.name+' ('+quote.quote.user_id+') · '+quote.quote.quota_gb+' GB · '+quote.quote.days+' days · '+quote.quote.amount_mmk+' MMK'))throw Object.assign(Error('Cancelled'),{status:409});
   const result=await post('/api/finance/manual-issues/'+quote.issue_id+'/confirm',{});status.textContent='Issuance: '+result.status+' · Telegram: '+result.customer_delivery;
  });
 }
 async function reloadEmbedded(signal){
  const id=embedded.id;
  if(!permissions.panels||(page==='clients'&&!permissions.keys)){message(body,'Access denied.');return}
  const [rows,cap,allocation]=await Promise.all([
   get('/api/panels/'+id+'/inbounds'),
   get('/api/panels/'+id+'/capacity').catch(()=>null),
   get('/api/panels/'+id+'/allocation-status').catch(()=>null)
  ]);
  if(signal.aborted)return;
  if(!Array.isArray(rows))throw Error('Invalid inbound response');
  const bar=CompactActionBar();body.append(bar);
  bar.append(ViewSwitcher(f.view,v=>{f.view=v;reload()}));
  if(page==='inbounds'){
   if(f.view==='cards')body.append(inboundCards(id,rows,cap,allocation,true));
   else body.append(records(rows,[['Inbound',i=>i.remark||'Inbound #'+i.id],['Protocol',i=>i.protocol],['Clients',i=>i.total_clients??'Unavailable'],
    ['Enabled',i=>i.enable===true?'Enabled':i.enable===false?'Disabled':'Unknown'],['Online',i=>i.online_clients??'Unavailable'],['Capacity',i=>{const v=inboundCapacityState(cap,i.id,id,Date.now(),i.enable);const cell=el('span',v.values?v.state+' · '+fmt(v.values[0])+' clients · '+fmt(v.values[1])+' reserved · '+(v.allocatable?fmt(v.values[2])+' available':'Not allocatable')+' / '+fmt(v.values[3]):'Unavailable','panel-list-capacity');return cell}]],
    (i,a)=>a.append(action('Details',()=>inboundDetails(id,i,cap,allocation))), 'list'));
   if(f.view==='list')expireInboundCapacity(body.lastElementChild,cap);
   return;
  }
  if(!f.inbound&&rows.length)f.inbound=String(rows[0].id);
  if(f.inbound&&!rows.some(i=>String(i.id)===f.inbound))f.inbound='';
  const inboundChoices=[['','Select inbound'],...rows.map(i=>[i.id,i.remark||'#'+i.id])];
  const statusChoices=[['','All statuses'],...['active','expired','disabled','unknown'].map(v=>[v,v])];
  const search=el('input');search.type='search';search.maxLength=128;search.value=f.search;search.placeholder='Search client name';search.setAttribute('aria-label','Search client name');
  const runSearch=()=>{f.search=search.value.trim();f.offset=0;reload()};
  const openFilters=()=>{
   const {d,content}=drawer('Client filters');d.classList.add('vpn-filter-sheet');
   const inboundSelect=options(inboundChoices,f.inbound,()=>{}),statusSelect=options(statusChoices,f.status,()=>{});
   content.append(labeled('Inbound',inboundSelect),labeled('Subscription status',statusSelect),
    action('Apply filters',()=>{f.inbound=inboundSelect.value;f.status=statusSelect.value;f.offset=0;d.close();reload()},'primary'));
  };
  const fields=FilterToolbar({search,onSearch:runSearch,onFilter:openFilters});fields.classList.add('client-spectrum-toolbar');
  const inline=fields.querySelector('.management-filter-fields');
  inline.append(labeled('Inbound',options(inboundChoices,f.inbound,v=>{f.inbound=v;f.offset=0;reload()})),
   labeled('Status',options(statusChoices,f.status,v=>{f.status=v;f.offset=0;reload()})));
  body.append(fields);
  if(!f.inbound){body.append(stateCard('Select an inbound','Choose an inbound in this panel to view its clients.'));return}
  const inbound=Number(f.inbound),params=new URLSearchParams({search:f.search,status:f.status,offset:String(f.offset)});
  const catalog=await get('/api/panels/'+id+'/inbounds/'+inbound+'/client-catalog?'+params);
  if(signal.aborted)return;
  if(String(catalog?.panel_id)!==String(id)||String(catalog?.inbound_id)!==String(inbound)||!Array.isArray(catalog.clients))throw Error('Unverified catalog scope');
  status.textContent=fmt(catalog.matched)+' matching clients in selected inbound · '+new Date(catalog.observed_at).toLocaleString();
  body.append(clientSummary(catalog,id,inbound));
  if(f.view==='cards')body.append(clientCards(catalog.clients,id,inbound,'Panel #'+id,rows.find(r=>r.id===inbound)?.remark||'Inbound #'+inbound));
  else body.append(panelClientList(catalog.clients,id,inbound,rows.find(r=>r.id===inbound)?.remark||'Inbound #'+inbound));
  if(catalog.matched>50||f.offset>0){
   const paging=el('div','','vpn-pagination'),prev=action('Previous',()=>{f.offset=Math.max(0,f.offset-50);reload()}),next=action('Next',()=>{f.offset+=50;reload()});
   paging.setAttribute('aria-label','Client pagination');prev.disabled=f.offset===0;next.disabled=f.offset+50>=catalog.matched;
   paging.append(prev,el('span',fmt(f.offset+1)+'–'+fmt(Math.min(f.offset+50,catalog.matched))+' of '+fmt(catalog.matched)),next);body.append(paging);
  }
 }
 async function reload(){
  controller?.abort();controller=new AbortController();const signal=controller.signal;
  root.prepend(status);status.textContent='';pageToolbar.freshness.update('loading');body.replaceChildren();
  try{
   if(embedded){await reloadEmbedded(signal);return}
   const [groupData,panelData]=await Promise.all([get('/api/server-groups'),get('/api/panels')]);
   if(signal.aborted||disposed)return;
   const groups=groupData.groups||[],panels=Array.isArray(panelData)?panelData:[];
   pageToolbar.freshness.update('fresh');
   if(page==='groups'){
    const bar=toolbar();viewSwitch(bar);
    if(f.view==='cards'){body.append(groupCards(groups,panels));return}
    const summaries=new Map();
    body.append(records(groups,[['Group',g=>cardTitle(g.display_name,()=>groupDetails(g,panels))],['Country',g=>g.country_code],['Status',g=>badge(g.status,g.status==='active'?'success':'warning')],['Panels',g=>g.panels?.length??0],['Capacity',g=>{const n=el('span','Loading…');summaries.set(g.id,n);return n}],['Priority',g=>g.priority]],(g,a)=>{
     a.append(groupMenu(g));
    },f.view));
    queueReads(groups,async(g,s)=>{const n=summaries.get(g.id);try{const v=await get('/api/server-groups/'+g.id+'/allocation-capacity',s);
     n.textContent=v.fresh?fmt(v.existing_clients)+' used · '+fmt(v.pending_reservations)+' reserved · '+fmt(v.available_capacity)+' free · '+v.panels.filter(p=>p.fresh).length+' connected':'Unavailable · '+v.state;
    }catch{n.textContent='Unavailable'}});return;
   }
   if(page==='panels'){
    const bar=toolbar();viewSwitch(bar);const caps=await get('/api/capacity').catch(()=>null);if(signal.aborted)return;
    if(f.view==='cards'){body.append(panelCards(panels,groups,caps));return}
    const groupOf=id=>groups.find(g=>(g.panels||[]).some(p=>p.id===id))?.display_name||'Unassigned';
    const sync=new Map();
    body.append(records(panels,[['Panel',p=>p.name],['Group',p=>groupOf(p.id)],['Synchronization',p=>{const n=el('span','Loading…');sync.set(p.id,n);return n}],['Capacity',p=>{const c=caps?.panels?.find(x=>x.panel_id===p.id);return c?.fresh?fmt(c.actual_clients+c.reserved_clients)+' / '+fmt(c.max_panel_clients)+' · '+fmt(c.available_clients)+' free':'Unavailable'}]],(p,a)=>a.append(action('Manage',e=>panelDetails(p,e.currentTarget)),action('Test',()=>{const {content}=drawer('Connection test');testPanel(p.id,content)})),f.view));
    queueReads(panels,async(p,s)=>{const n=sync.get(p.id);try{const v=await get('/api/panels/'+p.id+'/sync-status',s);n.textContent=(v.settings?.status||'Unknown')+' · '+(v.evidence?.fresh?'Fresh':'Stale or unknown')}catch{n.textContent='Unavailable'}});return;
   }
   if(page==='clients'){
    clientSearch(groups,panels);const viewBar=toolbar();viewSwitch(viewBar);
    if(!f.panel||!f.inbound){body.append(stateCard('Choose a scope','Open Filters to select a panel and inbound.'));return}
    const id=Number(f.panel),inbound=Number(f.inbound);
    const params=new URLSearchParams({search:f.search,status:f.status,offset:String(f.offset)});
    const catalog=await get('/api/panels/'+id+'/inbounds/'+inbound+'/client-catalog?'+params);
    if(signal.aborted)return;
    pageToolbar.freshness.update(Date.now()-new Date(catalog.observed_at).getTime()>120000?'stale':'fresh',null,catalog.observed_at);status.textContent=fmt(catalog.matched)+' matches';
    if(String(catalog?.panel_id)!==String(id)||String(catalog?.inbound_id)!==String(inbound)||!Array.isArray(catalog.clients))throw Error('Unverified catalog scope');
    body.append(clientSummary(catalog,id,inbound));
    if(f.view==='list')body.append(panelClientList(catalog.clients,id,inbound,'Inbound #'+inbound));else body.append(clientCards(catalog.clients,id,inbound,panels.find(p=>p.id===id)?.name||'Panel','Inbound #'+inbound));
    const paging=el('div','','vpn-pagination'),prev=button('Previous page',{variant:'icon',icon:'‹'}),next=button('Next page',{variant:'icon',icon:'›'});
    paging.setAttribute('role','navigation');paging.setAttribute('aria-label','Client pagination');
    prev.onclick=()=>{f.offset=Math.max(0,f.offset-50);reload()};next.onclick=()=>{f.offset+=50;reload()};
    prev.disabled=f.offset===0;next.disabled=f.offset+50>=catalog.matched;
    paging.append(prev,el('span',catalog.matched?fmt(f.offset+1)+'–'+fmt(Math.min(f.offset+50,catalog.matched))+' of '+fmt(catalog.matched):'0 results','vpn-context'),next);
    if(catalog.matched>50||f.offset>0)body.append(paging);return;
   }
   const bar=FilterToolbar();bar.classList.add('vpn-toolbar');body.append(bar);
   const groupOptions=[['','All groups'],...groups.map(g=>[g.id,g.display_name])];
   const available=()=>panels.filter(p=>!f.group||groups.find(g=>String(g.id)===f.group)?.panels?.some(x=>x.id===p.id));
   if(f.panel&&!available().some(p=>String(p.id)===f.panel)){f.panel='';f.inbound=''}
   bar.querySelector('.management-filter-fields').append(labeled('Server group',options(groupOptions,f.group,v=>{f.group=v;f.panel='';f.inbound='';f.offset=0;reload()})),
    labeled('Panel',options([['','Select panel'],...available().map(p=>[p.id,p.name])],f.panel,v=>{f.panel=v;f.inbound='';f.offset=0;reload()})));
   if(!f.panel){body.append(stateCard('Select a panel','Choose a panel to load its verified inbound data.'));return}
   const id=Number(f.panel);
   const [inbounds,cap,allocation]=await Promise.all([get('/api/panels/'+id+'/inbounds'),get('/api/panels/'+id+'/capacity').catch(()=>null),get('/api/panels/'+id+'/allocation-status').catch(()=>null)]);
   if(signal.aborted)return;
   if(page==='inbounds'){
    body.append(inboundCards(id,inbounds,cap,allocation));return;
   }
   bar.append(labeled('Inbound',options([['','Select inbound'],...inbounds.map(i=>[i.id,i.remark||'#'+i.id])],f.inbound,v=>{f.inbound=v;f.offset=0;reload()})));
   const search=el('input');search.type='search';search.maxLength=128;search.value=f.search;search.placeholder='Client name';
   const searchButton=action('Search',()=>{f.search=search.value.trim();f.offset=0;reload()});search.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();searchButton.click()}};
   bar.append(labeled('Search',search),labeled('Status',options([['','All statuses'],...['active','expired','disabled','unknown'].map(v=>[v,v])],f.status,v=>{f.status=v;f.offset=0;reload()})),searchButton);
   if(!f.inbound){body.append(stateCard('Select an inbound','Client search is scoped to the selected panel and inbound.'));return}
   const params=new URLSearchParams({search:f.search,status:f.status,offset:String(f.offset)});
   const catalog=await get('/api/panels/'+id+'/inbounds/'+Number(f.inbound)+'/client-catalog?'+params);
   if(signal.aborted)return;
   pageToolbar.freshness.update(Date.now()-new Date(catalog.observed_at).getTime()>120000?'stale':'fresh',null,catalog.observed_at);status.textContent=fmt(catalog.matched)+' matches';
   body.append(clientCards(catalog.clients,id,Number(f.inbound),panels.find(p=>p.id===id)?.name||'Panel'));
   const paging=el('div','','vpn-actions'),prev=action('Previous',()=>{f.offset=Math.max(0,f.offset-50);reload()}),next=action('Next',()=>{f.offset+=50;reload()});
   prev.disabled=f.offset===0;next.disabled=f.offset+50>=catalog.matched;paging.append(prev,el('span',fmt(f.offset+1)+'–'+fmt(Math.min(f.offset+50,catalog.matched))),next);body.append(paging);
  }catch(e){if(!signal.aborted&&!disposed){pageToolbar.freshness.update('unavailable');status.textContent='';message(body,failure(e))}}
 }
 function cleanup(){disposed=true;controller?.abort();pageToolbar.dispose();issueAction?.remove();for(const d of document.querySelectorAll('.vpn-drawer[open], .panel-management-dialog[open]'))d.close()}
 if(management){
  const dialog=panelDetails(management.panel,management.trigger,management.initialTab||0);
  dialog.addEventListener('close',()=>{disposed=true;controller?.abort();pageToolbar.dispose()},{once:true});
  return ()=>{if(dialog.open)dialog.close();disposed=true;controller?.abort();pageToolbar.dispose()};
 }
 cleanup.refresh=reload;reload();return cleanup;
}

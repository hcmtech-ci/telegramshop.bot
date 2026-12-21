import {cardSurface,CompactMetricGrid} from './compact-card.js';
import {request} from './api.js';
import {element as el} from './components.js';
import {capacityBar} from './charts.js';
import {PanelMonitorView} from './panel-monitor-view.js';
import {visibleModules} from './modules.js';
import {openDialog} from './appearance.js';
import {button} from './buttons.js';
import {iconNode} from './icons.js';
import {PageToolbar,DataFreshnessIndicator} from './management-ui.js';
import {overviewData} from './overview-data.js';

const num=n=>typeof n==='number'&&Number.isFinite(n)?new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n):'Unavailable';
const bytes=n=>{if(typeof n!=='number'||!Number.isFinite(n)||n<0)return 'Unavailable';const units=['B','KiB','MiB','GiB','TiB'];let i=0;while(n>=1024&&i<units.length-1){n/=1024;i++}return num(n)+' '+units[i]};
const allowed=(p,...names)=>names.every(n=>p[n]===true);
const pair=(a,b)=>a==null||b==null?'Unavailable':num(a)+' / '+num(b);
const choose=(label)=>{const wrap=el('label',label+' ','overview-select'),s=el('select');wrap.append(s);return [wrap,s]};
function options(s,items,value){s.replaceChildren(...items.map(([id,label])=>{const o=el('option',label);o.value=String(id);return o}));if(!items.some(([id])=>String(id)===value)&&value){const o=el('option','Selection unavailable');o.value=value;s.append(o)}s.value=value}

export function mountDashboard(root,permissions,revalidate,titleBar){
 let panel='',group='',auto=false,controller=null,timer=null,disposed=false,stopMonitor=null;
 const [scopeWrap,scope]=choose('Scope');
 options(scope,[['','All servers']],'');
 scopeWrap.classList.add('overview-scope');titleBar.append(scopeWrap);
 const tool=(label,icon)=>{const b=button(label,{variant:'outline'});b.classList.add('toolbar-action');b.replaceChildren(iconNode(icon),el('span',label,'action-label'));b.setAttribute('aria-label',label);b.title=label;return b};
 const refresh=tool('Refresh','refresh'),appearance=tool('Appearance','appearance'),filter=tool('Filters','filter');
 const autoBox=el('input');autoBox.type='checkbox';
 const autoLabel=el('label');autoLabel.append(autoBox,document.createTextNode(' Auto refresh'));
 const fields=document.getElementById('filter-fields');fields.replaceChildren(autoLabel);
 filter.setAttribute('aria-haspopup','dialog');filter.onclick=()=>openDialog(document.getElementById('dashboard-filter'),filter);
 appearance.setAttribute('aria-haspopup','dialog');appearance.onclick=()=>openDialog(document.getElementById('appearance'),appearance);
 const toolbar=PageToolbar(titleBar),freshness=DataFreshnessIndicator(refresh),controls=el('div','','dash-controls');
 controls.append(filter,freshness.element,appearance);toolbar.actions.append(controls);
 const status=el('p','','overview-context'),content=el('div','','overview-layout');status.setAttribute('role','status');root.append(status,content);
 const destinations=new Set(visibleModules(permissions).map(([id])=>id));
 function link(route,label){if(!destinations.has(route))return el('span',label);const a=el('a',label);a.href='#'+route;return a}
 function section(title,cls=''){const s=el('section','','overview-section '+cls);s.append(el('h2',title,'overview-heading'));content.append(s);return s}
 function metric(parent,label,value,route,tone,detail=''){
  const c=cardSurface(el('div','','overview-metric'),{kind:'metric'});c.dataset.tone=tone;
  const head=el('div','','overview-metric-head'),mark=el('span','','overview-mark');mark.append(iconNode(tone));head.append(mark,el('span',label));c.append(head,el('strong',value,'overview-value'));
  if(detail)c.append(el('small',detail,'overview-note'));
  if(destinations.has(route)){const a=link(route,'');a.className='overview-metric-link';a.setAttribute('aria-label',label+': '+value+' · Open '+route);c.append(a)}
  parent.append(c);return c;
 }
 function facts(parent,items){
  const list=el('div','','overview-facts');
  for(const [label,value,route] of items){
   const row=destinations.has(route)?link(route,''):el('div');
   row.className='overview-fact'+(destinations.has(route)?' overview-click-row':'');
   row.append(el('span',label),el('strong',value));list.append(row);
  }parent.append(list);
 }
 function groupSummary(result,g){
  if(!Array.isArray(g.panels))return 'Panels unavailable';
  const n=g.panels.length,part=overviewData(result,{group:String(g.id)});
  const capacity=n===0||part.panelActual==null?'Capacity unavailable':pair(part.panelActual,part.panelLimit)+' clients';
  const reports=Array.isArray(result.health)?result.health:result.health?.Panel!=null?[result.health]:null;
  const matched=reports&&g.panels.map(p=>reports.find(h=>String(h.Panel)===String(p.id)));
  const known=matched&&matched.every(h=>h&&h.Fresh===true&&['healthy','warning','critical','offline'].includes(h.Latest?.State));
  const health=known&&n>0?' · '+matched.filter(h=>h.Latest.State==='healthy').length+' healthy':'';
  return n+' '+(n===1?'panel':'panels')+' · '+capacity+health;
 }
 function schedule(){clearTimeout(timer);if(auto&&!document.hidden&&!disposed)timer=setTimeout(load,60000)}
 async function load(){
  if(disposed)return;clearTimeout(timer);controller?.abort();controller=new AbortController();const signal=controller.signal;
  refresh.disabled=true;freshness.update('loading');
  try{
   const session=await request('/api/console/session',{signal});
   if(signal.aborted)return;if(JSON.stringify(session.permissions)!==JSON.stringify(permissions)){revalidate();return}
  }catch{if(!signal.aborted){freshness.update('unavailable');revalidate()}return}
  const get=path=>request(path,{signal,timeout:30000}).catch(()=>null);
  const tasks={},panelAccess=allowed(permissions,'panels'),healthAccess=allowed(permissions,'panels','monitoring');
  if(panelAccess){tasks.panels=get('/api/panels');tasks.groups=get('/api/server-groups');tasks.overview=get('/api/overview'+(panel?'?panel_id='+encodeURIComponent(panel):''));tasks.capacity=get('/api/capacity')}
  if(healthAccess){tasks.health=get('/api/health'+(panel?'/'+encodeURIComponent(panel):''));tasks.stop=get('/api/health/global');tasks.alerts=get('/api/health/global/alerts')}
  if(allowed(permissions,'payments','wallet','keys'))tasks.finance=get('/api/console/dashboard');
  if(allowed(permissions,'keys','renewals','customers','payments','wallet','panels','monitoring'))tasks.ops=get('/api/recovery/overview');
  const result=Object.fromEntries(await Promise.all(Object.entries(tasks).map(async([k,v])=>[k,await v])));
  if(signal.aborted||disposed)return;
  const panels=Array.isArray(result.panels)?result.panels:[],groups=Array.isArray(result.groups?.groups)?result.groups.groups:[];
  const scopeValue=panel?'p:'+panel:group?'g:'+group:'';
  options(scope,[['','All servers'],...groups.map(g=>['g:'+g.id,g.display_name]),...panels.map(p=>['p:'+p.id,p.name])],scopeValue);
  scopeWrap.hidden=!panelAccess;
  const d=overviewData(result,{panel,group}),context=panel?(panels.find(p=>String(p.id)===panel)?.name||'Panel unavailable'):group?(groups.find(g=>String(g.id)===group)?.display_name||'Group unavailable'):'All servers';
  status.textContent=context+' · '+(panel||group?'Scoped infrastructure · Finance and operations are global':'Infrastructure overview');
  stopMonitor?.();stopMonitor=null;content.replaceChildren();
  if(panelAccess){
   const top=el('section','','overview-kpis');top.setAttribute('aria-label','Key infrastructure metrics');content.append(top);
   metric(top,'Total clients',num(d.clients),'clients','clients','Unique per panel');
   metric(top,'Online clients',num(d.online),'clients','monitoring','Reported online');
   metric(top,'Total inbounds',num(d.inboundTotal),'inbounds','inbounds',num(d.inboundActive)+' active');
   metric(top,'Panel capacity',pair(d.panelActual,d.panelLimit),'panels','panels',d.panelReserved==null?'Reservations unavailable':num(d.panelReserved)+' reserved');
   const split=el('div','','overview-split');content.append(split);
   const detail=el('section','','overview-section');detail.append(el('h2','Clients & capacity','overview-heading'));split.append(detail);
   facts(detail,[['Active clients',num(d.active),'clients'],['Expired clients',num(d.expired),'clients'],['Panels with free capacity',pair(d.availablePanels,d.panels),'panels'],['Inbounds active / disabled',pair(d.inboundActive,d.inboundDisabled),'inbounds'],['Full inbounds',num(d.inboundFull),'inbounds'],['Eligible inbound capacity',pair(d.inboundActual,d.inboundLimit),'inbounds'],]);
   const capacityDetails=el('details','','overview-capacity-details');capacityDetails.append(el('summary','Capacity breakdown'));
   facts(capacityDetails,[['Inbound reservations',num(d.inboundReserved),'inbounds'],['Panel reservations',num(d.panelReserved),'panels'],['Effective panel capacity',num(d.panelEffectiveLimit),'panels'],['Panel capacity free',num(d.panelAvailable),'panels']]);detail.append(capacityDetails);
   if(d.panelLimit!=null&&d.panelActual!=null&&d.panelReserved!=null)detail.append(capacityBar(d.panelActual,d.panelReserved,d.panelLimit));
   const gs=el('section','','overview-section');gs.append(el('h2','Server groups','overview-heading'));split.append(gs);
   if(!Array.isArray(result.groups?.groups))gs.append(el('p','Unavailable','overview-note'));
   else if(!groups.length)gs.append(el('p','No server groups','overview-note'));
   else for(const g of groups.filter(g=>!group||String(g.id)===group).filter(g=>!panel||g.panels?.some(p=>String(p.id)===panel))){
    const row=destinations.has('groups')?link('groups',''):el('div'),flag=el('span','','overview-flag');row.className='overview-group'+(destinations.has('groups')?' overview-click-row':'');
    if(/^[A-Z]{2}$/.test(g.country_code||'')){const img=el('img');img.src='/console/flags/'+g.country_code.toLowerCase()+'.svg';img.alt='';flag.append(img)}
    const info=el('div');info.append(el('strong',g.display_name),el('small',groupSummary(result,g),'overview-note'));row.append(flag,info);gs.append(row);
   }
  }
  if(healthAccess){
   const health=section('Server health','overview-health'),reports=Array.isArray(result.health)?result.health:result.health?.Panel!=null?[result.health]:null;
   const ids=d.selected?new Set(d.selected.map(p=>String(p.id))):null;
   const rows=reports&&ids?reports.filter(h=>ids.has(String(h.Panel))):null;
   const complete=rows&&ids&&rows.length===ids.size;
   facts(health,[['Healthy panels',complete?num(rows.filter(h=>h.Fresh&&h.Latest?.State==='healthy').length):'Unavailable','health'],['Stale / unknown',complete?num(rows.filter(h=>!h.Fresh||!h.Latest||h.Latest.State==='unknown').length):'Unavailable','health'],['Emergency Stop',result.stop?.GlobalStop===true?'Active':result.stop?.GlobalStop===false?'Inactive':'Unavailable','health'],['Recent global alerts',Array.isArray(result.alerts)?num(result.alerts.length):'Unavailable','health']]);
   const hostPanel=panel || (d.selected?.length===1?String(d.selected[0].id):'');
   if(hostPanel){
    const name=panels.find(p=>String(p.id)===hostPanel)?.name||'Selected panel';
    stopMonitor=PanelMonitorView(health,hostPanel,{name,onDenied:()=>revalidate()});
   }else health.append(el('p','Select an individual panel for live VPN panel metrics. HCM host metrics unavailable.','overview-note'));
  }
  const business=el('div','','overview-split');content.append(business);
  if(allowed(permissions,'payments','wallet','keys')){
   const sec=el('section','','overview-section');sec.append(el('h2','Finance · Global','overview-heading'));business.append(sec);
   const f=result.finance?.finance;facts(sec,[['Completed order value',f?.completed_order_value_mmk==null?'Unavailable':num(f.completed_order_value_mmk)+' MMK','orders'],['Pending top-ups',num(f?.pending_topups),'topups'],['Ledger entries',num(f?.ledger_entries),'transactions']]);
  }
  if(tasks.ops){const sec=el('section','','overview-section');sec.append(el('h2','Operations · Global','overview-heading'));business.append(sec);
   facts(sec,[['Pending operations',num(result.ops?.pending),'operations'],['Failed operations',num(result.ops?.failed),'operations'],['Needs reconciliation',num(result.ops?.reconciliation_required),'operations']])}
  freshness.update(Object.values(result).some(v=>v!=null)?'fresh':'unavailable');
  refresh.disabled=false;schedule();
 }
 scope.onchange=()=>{stopMonitor?.();stopMonitor=null;content.replaceChildren();const v=scope.value;panel=v.startsWith('p:')?v.slice(2):'';group=v.startsWith('g:')?v.slice(2):'';load()};
 refresh.onclick=load;
 autoBox.onchange=()=>{auto=autoBox.checked;schedule()};
 const visibility=()=>{if(document.hidden){clearTimeout(timer);controller?.abort();refresh.disabled=false}else if(auto)load()};
 document.addEventListener('visibilitychange',visibility);load();
 return ()=>{disposed=true;stopMonitor?.();controller?.abort();clearTimeout(timer);freshness.dispose();toolbar.dispose();document.removeEventListener('visibilitychange',visibility);for(const id of ['dashboard-filter','metric-detail','appearance']){const d=document.getElementById(id);if(d.open)d.close()}fields.replaceChildren();scopeWrap.remove()};
}

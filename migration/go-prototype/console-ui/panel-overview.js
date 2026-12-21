import {PanelSelectedHeader,replacePanelHeader} from './panel-selected-header.js';
import {panelNavigation} from './panel-navigation.js';
import {PanelSection} from './panel-sections.js';
import {element as el,stateCard} from './components.js';
import {request} from './api.js';
import {button} from './buttons.js';
import {iconNode} from './icons.js';
import {PanelCapacitySummary} from './panel-capacity-summary.js';
import {PanelMonitorView} from './panel-monitor-view.js';
import {panelOverviewData,freshPanelCapacity} from './panel-overview-data.js';
import {openPanelManagement,openPanelInbounds} from './vpn.js';

const number=n=>n==null?'Unavailable':new Intl.NumberFormat().format(n);
const bytes=n=>{
 if(n==null||!Number.isFinite(n)||n<0)return 'Unavailable';
 const units=['B','KiB','MiB','GiB','TiB','PiB'];let i=0;
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n)+' '+units[i];
};
function duration(n){
 if(typeof n!=='number'||!Number.isFinite(n)||n<0)return 'Unavailable';
 const minutes=Math.floor(n/60);return Math.floor(minutes/1440)+'d '+Math.floor(minutes%1440/60)+'h '+minutes%60+'m';
}
function section(title,icon){
 const box=el('section','','panel-overview-section'),h=el('h2',title);h.prepend(iconNode(icon));box.append(h);return box;
}
function fact(label,value){const row=el('div','','panel-overview-fact');row.append(el('span',label),el('strong',value));return row}
function control(label,fn,variant='secondary'){const b=button(label,{variant});b.onclick=fn;return b}
export function mountPanelOverview(root,id,session,revalidate,titleBar,tab='overview',inbound=''){
 if(tab!=='overview'){
  const back=el('a','All panels','panel-overview-back');back.href='#panels';titleBar.append(back);
  const content=el('div','','panel-section-content'),header=el('div','','panel-selected-host');
  let controller=null,dispose=null,closeManagement=null,disposed=false,panel=null,group=null,report=null;
  root.append(header,panelNavigation(id,tab,session.permissions),content);
  function mount(){dispose?.();content.replaceChildren();dispose=PanelSection(content,tab,id,session,revalidate,inbound)}
  async function loadHeader(){
   controller?.abort();controller=new AbortController();const signal=controller.signal;
   const get=path=>request(path,{signal,timeout:30000}).catch(e=>{if(e.status===401||e.status===403)throw e;return null});
   try{
    const [config,groups,health]=await Promise.all([get('/api/panels/'+id),get('/api/server-groups'),session.permissions.monitoring?get('/api/health/'+id):null]);
    if(disposed||signal.aborted)return;
    const p=config?.panel||config;if(String(p?.id)!==String(id)){panel=group=report=null;paintHeader();return}
    panel=p;group=groups?.groups?.find(g=>g.panels?.some(x=>String(x.id)===String(id)));report=health;paintHeader();
   }catch(e){if(!signal.aborted&&!disposed){panel=group=report=null;replacePanelHeader(header,null);if(e.status===401||e.status===403)revalidate()}}
  }
  const refresh=()=>{loadHeader();if(dispose?.refresh)dispose.refresh();else mount()};
  function paintHeader(){
   replacePanelHeader(header,PanelSelectedHeader(panel||{id},group,{report,onRefresh:refresh,onManage:panel&&session.permissions.panels?e=>{
    closeManagement?.();closeManagement=openPanelManagement(panel,session,e.currentTarget,revalidate);
   }:null}));
  }
  paintHeader();mount();loadHeader();
  return ()=>{disposed=true;controller?.abort();replacePanelHeader(header,null);dispose?.();closeManagement?.();back.remove()};
 }
 let disposed=false,controller=null,stopMonitor=null,closeManagement=null,timer=null,capacityTimer=null,live=null,report=null,sync=null,panel=null;
 const actions=el('div','','panel-overview-actions'),back=el('a','All panels','panel-overview-back');
 back.href='#panels';actions.append(back);titleBar.append(actions);
 const tabs=panelNavigation(id,'overview',session.permissions);
 const status=el('p','','panel-overview-source');status.setAttribute('role','status');
 const header=el('div','','panel-selected-host'),body=el('div','','panel-overview-body'),monitorHost=el('div','','panel-overview-monitor');let detailsTarget=null;root.append(header,tabs,status,body);
 const get=(path,signal)=>request(path,{signal,timeout:30000});
 const schedule=()=>{clearTimeout(timer);if(!disposed&&!document.hidden)timer=setTimeout(load,15000)};
 function paintDetails(target){
  target.replaceChildren(el('h2','Service status'));
  const fresh=live?.freshness==='fresh'?live.reading:null;
  const health=report?.Fresh===true&&String(report?.Panel)===String(id)?report.Latest:null;
  const services=fresh?.services;
  const syncAtMs=Date.parse(sync?.evidence?.observed_at||'');
  const syncFresh=sync?.evidence?.fresh===true&&Number.isFinite(syncAtMs)&&syncAtMs<=Date.now()+1000&&Date.now()-syncAtMs<=15000;
  const syncAt=sync?.evidence?.observed_at;
  for(const [label,value] of [
   ['Panel service',services?.panel||'Unavailable'],['Xray service',services?.xray||'Unavailable'],
   ['Uptime',duration(fresh?.uptime_seconds)],['API status',health?.API||'Unavailable'],
   ['Synchronization',syncFresh?'Fresh'+(syncAt?' · '+new Date(syncAt).toLocaleString():''):sync?.evidence?'Stale':'Unavailable']
  ])target.append(fact(label,value));
 }
 function render(data,group){
  clearTimeout(capacityTimer);body.replaceChildren();
  if(!data.panel){replacePanelHeader(header,null);stopMonitor?.();stopMonitor=null;body.append(stateCard('Panel unavailable','The selected panel could not be verified.'));return}
  panel=data.panel;report=data.health;

  const intro=PanelSelectedHeader(panel,group,{report,onRefresh:()=>load(),onManage:session.permissions.panels?e=>{
   closeManagement?.();closeManagement=openPanelManagement(panel,session,e.currentTarget,revalidate);
  }:null});
  replacePanelHeader(header,intro);
  const kpis=el('div','','panel-overview-kpis');
  kpis.append(fact('Total inbounds',number(data.inboundCount)),fact('Total clients',number(data.clients)),fact('Online clients',number(data.online)));body.append(kpis,el('p',(data.enabledInbounds==null?'':'Inbounds: '+number(data.enabledInbounds)+' enabled · '+number(data.disabledInbounds)+' disabled. ')+'Panel clients count unique identities; inbound counts are attachments. Online counts are reported separately.','overview-note'));
  const capacityNode=PanelCapacitySummary(freshPanelCapacity(data.capacity)?data.capacity:null);
  body.append(capacityNode);
  const details=section('Service status','settings');detailsTarget=details;
  body.append(monitorHost);paintDetails(details);
  if(session.permissions.monitoring){
   if(!stopMonitor)stopMonitor=PanelMonitorView(monitorHost,id,{name:panel.name,onState:s=>{live=s;if(detailsTarget)paintDetails(detailsTarget)},onDenied:()=>{body.replaceChildren(stateCard('Access denied','Refresh your session.'));revalidate()}});
  }else monitorHost.replaceChildren(el('p','Panel monitoring unavailable for this account.','muted'));
  const split=el('div','','panel-overview-split'),inbound=section('Inbound capacity','inbounds');
  const caps=freshPanelCapacity(data.capacity)&&Array.isArray(data.capacity.inbounds)?data.capacity.inbounds:null;
  if(!data.inbounds||!caps)inbound.append(el('p','Capacity unavailable','muted'));
  else if(!data.inbounds.length)inbound.append(el('p','No inbounds','muted'));
  else{
   for(const row of data.inbounds.slice(0,5)){
    const c=caps.find(x=>String(x.inbound_id)===String(row.id));
    inbound.append(fact(row.remark||'Inbound #'+row.id,c?number(c.actual_clients)+' / '+number(c.max_clients)+(c.reserved_clients!=null?' · '+number(c.reserved_clients)+' reserved':''):'Unavailable'));
   }
  }
  inbound.append(control('View panel inbounds',()=>openPanelInbounds(id),'ghost'));
  clearTimeout(capacityTimer);
  if(freshPanelCapacity(data.capacity)){
   const remaining=Date.parse(data.capacity.last_successful_sync)+15001-Date.now();
   capacityTimer=setTimeout(()=>{
    capacityNode.replaceWith(PanelCapacitySummary(null));
    inbound.replaceChildren(el('h2','Inbound capacity'),el('p','Capacity unavailable · evidence expired','muted'),
     control('View panel inbounds',()=>openPanelInbounds(id),'ghost'));
   },Math.max(1,remaining));
  }
  const traffic=section('Traffic totals','network');
  traffic.append(fact('Upload',bytes(data.upload)),fact('Download',bytes(data.download)),el('p','Reported inbound counters · selected panel','muted'));
  split.append(inbound,details);body.append(split,traffic);
 }
 async function load(){
  if(disposed)return;clearTimeout(timer);controller?.abort();controller=new AbortController();const signal=controller.signal;
  status.textContent='Refreshing panel observations…';
  const safe=path=>get(path,signal).catch(e=>{if(e.status===401||e.status===403)throw e;return null});
  try{
   const [overview,capacity,health,groups,synchronization]=await Promise.all([
    safe('/api/overview?panel_id='+id),safe('/api/panels/'+id+'/capacity'),
    session.permissions.monitoring?safe('/api/health/'+id):null,
    safe('/api/server-groups'),safe('/api/panels/'+id+'/sync-status')
   ]);
   if(signal.aborted||disposed)return;
   const data=panelOverviewData(id,{overview,capacity,health});
   const group=Array.isArray(groups?.groups)?groups.groups.find(g=>Array.isArray(g.panels)&&g.panels.some(p=>String(p.id)===String(id))):null;
   sync=synchronization;render(data,group);
   status.textContent='Panel response refreshed · '+new Date().toLocaleTimeString()+' · source freshness shown per metric';
  }catch(e){
   if(signal.aborted||disposed)return;
   stopMonitor?.();stopMonitor=null;replacePanelHeader(header,null);body.replaceChildren(stateCard('Unavailable','Panel access or observations could not be verified.'));
   status.textContent='Unavailable';if(e.status===401||e.status===403)revalidate();
  }finally{if(!signal.aborted){schedule()}}
 }
 const visibility=()=>{if(document.hidden){clearTimeout(timer);controller?.abort()}else load()};
 document.addEventListener('visibilitychange',visibility);load();
 return ()=>{disposed=true;replacePanelHeader(header,null);clearTimeout(timer);clearTimeout(capacityTimer);controller?.abort();stopMonitor?.();closeManagement?.();document.removeEventListener('visibilitychange',visibility);actions.remove()};
}

import {iconNode} from './icons.js';
import {element as el,stateCard} from './components.js';
import {request} from './api.js';
import {PanelMonitorView} from './panel-monitor-view.js';
import {CompactSettingsList} from './compact-settings-list.js';
import {mountPanelRecords,openPanelManagement} from './vpn.js';
import {trafficSummary,formatTrafficBytes} from './panel-overview-data.js';
const bytes=formatTrafficBytes;
export function PanelSection(root,tab,id,session,revalidate,inbound=''){
 if(tab==='inbounds'||tab==='clients')return mountPanelRecords(root,tab,id,session,revalidate,inbound);
 const controller=new AbortController();let disposed=false,stop=null,closeManagement=null;
 const get=path=>request(path,{signal:controller.signal,timeout:30000});
 if(tab==='traffic'){
  root.classList.add('panel-traffic-dashboard');
  const totals=el('section','','panel-overview-section'),monitor=el('div','','panel-overview-monitor');
  totals.append(el('h2','Inbound traffic totals'),el('p','Loading verified counters…','muted'));root.append(totals,monitor);
  get('/api/overview?panel_id='+id).then(overview=>{
   if(disposed)return;
   const table=el('table','','traffic-summary-table'),head=el('thead'),hr=el('tr');
   for(const [label,key] of [['Source','source'],['Received','received'],['Sent','sent'],['Total','total']]){
    const th=el('th',label);th.scope='col';th.dataset.metric=key;if(key!=='source')th.prepend(iconNode(key==='received'?'download':key==='sent'?'upload':'layers'));hr.append(th)
   }head.append(hr);table.append(head);
   const body=el('tbody');
   for(const row of trafficSummary(id,overview)){
    const tr=el('tr'),th=el('th',row.source);th.scope='row';tr.append(th);
    for(const key of ['received','sent','total']){
     const td=el('td',bytes(row[key]));td.dataset.metric=key;if(row[key]==null)td.classList.add('traffic-unavailable');tr.append(td)
    }body.append(tr)
   }table.append(body);
   const note=el('p','VPN uses panel inbound up (received) and down (sent). Host RX is received and TX is sent. Host cumulative counters are unavailable; host rates include non-VPN traffic.','traffic-summary-note');
   const info=el('details','','traffic-info'),summary=el('summary','ⓘ');
   summary.setAttribute('aria-label','Traffic counter definitions');info.append(summary,el('p',note.textContent,'traffic-info-content'));
   const heading=el('div','','traffic-summary-heading');heading.append(el('h2','Traffic totals'),info);
   totals.classList.add('traffic-summary');totals.replaceChildren(heading,table,note);

  }).catch(e=>{if(disposed)return;totals.replaceChildren(stateCard('Unavailable','Traffic counters could not be verified.'));if(e.status===401||e.status===403)revalidate()});
  if(session.permissions.monitoring)stop=PanelMonitorView(monitor,id,{name:'Panel #'+id,networkOnly:true,onDenied:()=>{root.replaceChildren(stateCard('Access denied','Refresh your session.'));revalidate()}});
  else monitor.append(el('p','Host network history requires monitoring permission.','muted'));
 }else if(tab==='settings'){
  root.append(el('p','Loading panel settings…','muted'));
  Promise.all([get('/api/panels/'+id),get('/api/panels/'+id+'/allocation-status')]).then(([config,allocation])=>{
   if(disposed)return;
   const p=config?.panel||config;
   if(!p||String(p.id)!==String(id)||!allocation)throw Error('Unverified panel');
   const open=index=>e=>{closeManagement?.();closeManagement=openPanelManagement({id,name:p.name,enabled:p.enabled},session,e.currentTarget,revalidate,index)};
   root.replaceChildren(CompactSettingsList([{title:'Panel settings',items:[
    {label:'Configuration',icon:'settings',value:p.enabled?'Configured enabled':'Configured disabled',open:open(1)},
    {label:'Allocation',icon:'groups',value:'Mode: '+(allocation.mode||'Unknown'),open:open(2)},
    {label:'Safety',icon:'shield',value:'Protected panel controls',open:open(3)}
   ]}]));
  }).catch(e=>{if(disposed)return;root.replaceChildren(stateCard('Unavailable','Panel settings could not be verified.'));if(e.status===401||e.status===403)revalidate()});
 }
 return ()=>{disposed=true;controller.abort();stop?.();closeManagement?.()};
}

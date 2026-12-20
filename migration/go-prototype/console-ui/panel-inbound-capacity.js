import {element as el} from './components.js';
import {capacityBar} from './charts.js';
import {freshPanelCapacity} from './panel-overview-data.js';
const valid=n=>Number.isSafeInteger(n)&&n>=0;
const fmt=n=>valid(n)?new Intl.NumberFormat().format(n):'Unavailable';
export function inboundCapacityValues(cap,id,panelId,now=Date.now()){
 const c=String(cap?.panel_id)===String(panelId)&&freshPanelCapacity(cap,now)?cap.inbounds?.find(x=>String(x.inbound_id)===String(id)):null;
 const values=[c?.actual_clients,c?.reserved_clients,c?.available_clients,c?.max_clients];
 return values.every(valid)?values:null;
}
export function inboundCapacityState(cap,id,panelId,now=Date.now(),enabled=true){
 const values=inboundCapacityValues(cap,id,panelId,now);
 const row=values?cap.inbounds.find(x=>String(x.inbound_id)===String(id)):null;
 if(!values||typeof row?.eligible!=='boolean')return {values:null,state:'Unavailable',allocatable:false};
 if(enabled!==true||!row.eligible)return {values,state:'Unavailable',allocatable:false};
 const [clients,reserved,available,limit]=values;
 const state=limit===0||clients+reserved>=limit||row.full===true?'Full':(clients+reserved)/limit>=.8?'Nearly full':'Available';
 return {values,state,allocatable:true};
}
export function InboundCapacity(cap,id,panelId,enabled){
 const box=el('div','','panel-inbound-capacity');
 const {values,state,allocatable}=inboundCapacityState(cap,id,panelId,Date.now(),enabled);
 const known=values!==null;
 const metrics=el('div','','panel-inbound-metrics');
 ['Clients','Reserved','Available','Limit'].forEach((label,i)=>{
  const cell=el('div');cell.append(el('span',label),el('strong',known&&(i!==2||allocatable)?fmt(values[i]):'—'));metrics.append(cell);
 });
 const status=el('span',state,'panel-capacity-state');status.dataset.state=state;
 box.append(status,metrics);
 if(known&&!allocatable)box.append(el('span',fmt(values[2])+' unused slots · not allocatable','muted panel-unused-note'));
 if(known)box.append(capacityBar(values[0],values[1],values[3]));
 else box.append(el('span','Capacity unavailable','muted'));
 return box;
}
export function expireInboundCapacity(root,cap){
 if(!freshPanelCapacity(cap))return;
 const delay=Date.parse(cap.last_successful_sync)+15001-Date.now();
 setTimeout(()=>{
  if(!root.isConnected)return;
  root.querySelectorAll('.panel-list-capacity').forEach(n=>n.textContent='Capacity evidence expired');
  for(const box of root.querySelectorAll('.panel-inbound-capacity')){
   box.querySelectorAll('strong').forEach(n=>n.textContent='—');
   const status=box.querySelector('.panel-capacity-state');if(status){status.textContent='Unavailable';status.dataset.state='Unavailable'}
   box.querySelectorAll('.panel-unused-note').forEach(n=>n.remove());
   box.querySelector('.capacity-track')?.replaceWith(el('span','Capacity evidence expired','muted'));
  }
 },Math.max(1,delay));
}

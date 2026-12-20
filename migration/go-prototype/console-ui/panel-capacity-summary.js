import {element as el} from './components.js';
import {iconNode} from './icons.js';

const numbers=new Intl.NumberFormat(undefined,{maximumFractionDigits:1});
export function capacitySummaryValues(cap){
 const valid=n=>Number.isSafeInteger(n)&&n>=0;
 if(!cap?.fresh||![cap.actual_clients,cap.reserved_clients,cap.available_clients,cap.effective_panel_maximum].every(valid))return null;
 const clients=cap.actual_clients,reserved=cap.reserved_clients,available=cap.available_clients,limit=cap.effective_panel_maximum;
 const occupied=clients+reserved;
 if(!Number.isSafeInteger(occupied))return null;
 return {clients,reserved,available,limit,occupied,percent:limit>0?occupied/limit*100:null,
  configuredLimit:valid(cap.max_panel_clients)?cap.max_panel_clients:null};
}

export function PanelCapacitySummary(cap){
 const section=el('section','','panel-management-capacity');
 section.append(el('h3','Capacity'));
 const data=capacitySummaryValues(cap),grid=el('div','','panel-capacity-grid');
 const metrics=[['Clients','clients','clients'],['Reserved','layers','reserved'],['Available','circle','available'],['Limit','panels','limit']];
 for(const [label,icon,key] of metrics){
  const cell=el('div','','panel-capacity-cell');cell.dataset.metric=key;
  const heading=el('span','','panel-capacity-label');heading.append(iconNode(icon),el('span',label));
  cell.append(heading,el('strong',data?numbers.format(data[key]):'—'));grid.append(cell);
 }
 section.append(grid);
 if(!data){section.append(el('p','Capacity unavailable · fresh allocator evidence required','muted'));return section}
 const bar=el('div','','panel-capacity-track');
 bar.setAttribute('role','img');
 const percent=data.percent==null?'Percentage unavailable':numbers.format(data.percent)+'%';
 bar.setAttribute('aria-label',numbers.format(data.clients)+' clients, '+numbers.format(data.reserved)+' reserved, '+numbers.format(data.available)+' available, limit '+numbers.format(data.limit)+'; '+percent+' occupied');
 let remaining=100;
 for(const [key,count] of [['clients',data.clients],['reserved',data.reserved],['available',data.available]]){
  const width=data.limit>0?Math.min(remaining,count/data.limit*100):0;
  const segment=el('span');segment.dataset.metric=key;segment.style.width=width+'%';bar.append(segment);remaining-=width;
 }
 const occupied=el('p','','panel-capacity-occupied');
 occupied.append(el('strong','Occupied: '+numbers.format(data.occupied)+' / '+numbers.format(data.limit)),el('span',percent));
 section.append(bar,occupied);
 if(data.configuredLimit!=null&&data.configuredLimit!==data.limit)
  section.append(el('p','Configured panel limit: '+numbers.format(data.configuredLimit)+' · effective limit reflects eligible inbounds.','muted'));
 if(data.occupied>data.limit)section.append(el('p','Over effective capacity','panel-capacity-over'));
 return section;
}

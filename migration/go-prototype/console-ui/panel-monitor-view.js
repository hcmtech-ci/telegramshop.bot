import {element as el} from './components.js';
import {button} from './buttons.js';
import {iconNode} from './icons.js';
import {subscribePanelMonitor} from './monitor-poll.js';
import {monitorRanges,hostValues,hasCoverage,hostCounterLabel} from './monitor-series.js';
import {SpectrumArea,speedLabel} from './spectrum-chart.js';
const fmt=n=>new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n);
function bytes(n){
 if(!Number.isFinite(n)||n<0)return 'Unavailable';
 const units=['B','KiB','MiB','GiB','TiB'];let i=0;while(n>=1024&&i<units.length-1){n/=1024;i++}return fmt(n)+' '+units[i];
}
const definitions=[
 ['CPU','cpu','cpu','%'],['RAM','ram','ram','%'],
 ['Storage','disk','storage','%'],['Network','rx','network','B/s']
];
export function PanelMonitorView(root,id,{name='',onDenied=()=>{},onState=()=>{},networkOnly=false}={}){
 const section=el('section','','spectrum-monitor'),head=el('div','','spectrum-header');
 const title=el('h3',networkOnly?'Live host network':'Panel metrics');title.prepend(iconNode('monitoring'));
 const controls=el('div','','spectrum-controls'),state=el('span','Loading','spectrum-state');
 state.setAttribute('role','status');
 const label=el('label','History '),select=el('select');select.setAttribute('aria-label','Monitoring history range');
 const empty=el('option','No history');empty.value='';empty.disabled=true;select.append(empty);
 for(const [key] of monitorRanges){const opt=el('option',key);opt.value=key;opt.disabled=true;select.append(opt)}
 label.append(select);controls.append(state,label);head.append(title,controls);
 const source=el('p',networkOnly?'Verified host network rates · '+name+' · includes non-VPN traffic':'VPN panel · '+name+' · HCM host metrics unavailable','overview-note');
 const grid=el('div','','spectrum-grid'),cards=new Map();
 let range='2m',latest=null,subscription=null,disposed=false;
 for(const [label,key,accent] of (networkOnly?definitions.filter(d=>d[1]==='rx'):definitions)){
  const card=el(networkOnly?'div':'button','','spectrum-card');if(!networkOnly)card.type='button';card.dataset.series=key;
  const heading=el('span','','spectrum-card-title');heading.append(iconNode(accent),el('span',label));
  const value=el(networkOnly?'div':'strong','','spectrum-value'),plot=el('div','','spectrum-plot'),legend=el('span','','spectrum-legend');
  card.append(heading,value,plot,legend);grid.append(card);cards.set(key,{card,value,plot,legend,deferred:false});
  if(networkOnly)plot.addEventListener('focusout',()=>queueMicrotask(()=>{
   if(!disposed&&latest&&cards.get(key)?.deferred&&!plot.contains(document.activeElement))paint(latest);
  }));
  if(!networkOnly)card.onclick=()=>{
   if(!latest)return;
   const data=latest.ranges[range],points=data?.series[key]||[],second=key==='rx'?(data?.series.tx||[]):[];
   if(!hasCoverage(points,range)&&!hasCoverage(second,range))return;
   const dialog=el('dialog'),close=button('Close',{variant:'secondary'}),end=Date.now()/1000,duration=monitorRanges.find(([r])=>r===range)[1];
   dialog.append(el('h2',name+' · '+label+' · '+range),SpectrumArea(key==='rx'?[points,second]:[points],{label,unit:key==='rx'?'B/s':'%',start:end-duration,end,secondaryLabel:'Upload'}),
    el('p',range==='24h'?'Hourly averages from stored observations.':'Recorded VPN panel observations.','overview-note'),close);
   close.onclick=()=>dialog.close();document.body.append(dialog);dialog.addEventListener('close',()=>{dialog.remove();card.focus()},{once:true});dialog.showModal();
  };
 }
 section.append(head);if(!networkOnly)section.append(source);section.append(grid);if(networkOnly)section.append(source);root.append(section);
 function paint(data){
  if(disposed)return;latest=data;onState(data);if(data.denied){section.remove();onDenied();return}
  const now=Date.now()/1000,h=data.reading,values=hostValues(h);
  if(networkOnly)source.textContent='Verified host network rates · '+name+' · includes non-VPN traffic · '+hostCounterLabel(h?.network_totals);
  state.title=h?'Source observation: '+new Date(h.sampled_at*1000).toLocaleString():'No fresh source observation';
  state.dataset.state=data.freshness;state.textContent=data.freshness==='fresh'?'Fresh · '+Math.max(0,Math.floor(now-h.sampled_at))+'s ago':data.freshness==='stale'?'Stale':data.freshness==='loading'?'Loading':'Unavailable';
  const available=r=>networkOnly?(hasCoverage(data.ranges[r]?.series.rx,r)||hasCoverage(data.ranges[r]?.series.tx,r)):data.ranges[r]?.available;
  for(const opt of select.options)opt.disabled=!opt.value||!available(opt.value);
  if(!available(range)){
   const first=monitorRanges.find(([r])=>available(r));
   if(first){range=first[0]}
  }
  const any=monitorRanges.some(([r])=>available(r));select.value=any?range:'';select.disabled=!any;
  const duration=monitorRanges.find(([r])=>r===range)[1],series=data.ranges[range]?.series||{};
  const display={cpu:values.cpu==null?'Unavailable':fmt(values.cpu)+'%',ram:h?.memory?bytes(h.memory.used)+' / '+bytes(h.memory.total):'Unavailable',
   disk:h?.disk?bytes(h.disk.used)+' / '+bytes(h.disk.total):'Unavailable',
   rx:values.rx==null&&values.tx==null?'Unavailable':'↓ '+bytes(values.rx)+'/s · ↑ '+bytes(values.tx)+'/s'};
  for(const [label,key] of (networkOnly?definitions.filter(d=>d[1]==='rx'):definitions)){
   const entry=cards.get(key),{card,value,plot,legend}=entry;
   if(networkOnly){value.classList.add('traffic-live-rates');value.replaceChildren();
    for(const [label,k,icon] of [['RX','rx','download'],['TX','tx','upload']]){
     const rate=el('span','','traffic-live-rate');rate.dataset.series=k==='rx'?'download':'upload';rate.append(iconNode(icon),el('span',label),el('strong',speedLabel(values[k])));value.append(rate);
    }value.setAttribute('aria-label','Live host network rates');
   }else value.textContent=display[key];
   const first=series[key]||[],second=key==='rx'?(series.tx||[]):[];
   const supported=hasCoverage(first,range)||hasCoverage(second,range);
   if(networkOnly&&plot.contains(document.activeElement))entry.deferred=true;
   else {entry.deferred=false;plot.replaceChildren(supported?SpectrumArea(key==='rx'?[first,second]:[first],{label,unit:key==='rx'?'B/s':'%',start:now-duration,end:now,secondaryLabel:'Upload',axes:networkOnly,aggregate:range==='24h',live:values,liveAt:h?.sampled_at}):el('span','No history','overview-note'));}
   legend.replaceChildren();if(networkOnly){legend.hidden=true;continue}
   if(key==='rx'&&supported){legend.append(el('span','↓ Download','spectrum-download'),document.createTextNode(' · '),el('span','↑ Upload','spectrum-upload'))}else legend.textContent=supported?(range==='24h'?'Hourly averages':'Recorded samples'):'Insufficient history';
   if(key==='rx')legend.append(el('span',hostCounterLabel(h?.network_totals),'overview-note'));
   if(!networkOnly){card.disabled=!supported;card.setAttribute('aria-label',label+' '+display[key]+(supported?' · Expand history':' · No history'))}
  }
 }
 select.onchange=()=>{range=select.value;if(latest)paint(latest)};
 subscription=subscribePanelMonitor(id,paint);
 return ()=>{disposed=true;subscription.dispose();section.remove()};
}

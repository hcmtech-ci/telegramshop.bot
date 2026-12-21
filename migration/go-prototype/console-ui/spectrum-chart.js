import {iconNode} from './icons.js';
import {element as el} from './components.js';
let nextId=0;
const ns='http://www.w3.org/2000/svg';
function svg(tag,attrs={}){const n=document.createElementNS(ns,tag);for(const [k,v] of Object.entries(attrs))n.setAttribute(k,String(v));return n}
// At most 240 observations per series. Missing intervals remain gaps.
export function SpectrumArea(series,{label,unit='%',start,end,secondaryLabel='',axes=false,aggregate=false,live=null,liveAt=null}={}){
 const box=el('div','','spectrum-chart'),graphic=svg('svg',{viewBox:'0 0 240 64',preserveAspectRatio:'none',role:'img'});
 const all=series.flat().filter(p=>Number.isFinite(p?.value)&&p.value>=0&&Number.isFinite(p.at));
 if((!all.length&&!axes)||!Number.isFinite(start)||!Number.isFinite(end)||end<=start){box.append(el('span','No history','overview-note'));return box}
 const max=unit==='%'?100:Math.max(1,...all.map(p=>p.value));
 const defs=svg('defs');graphic.append(defs);
 if(axes)for(const y of [4,22.67,41.33,60])graphic.append(svg('line',{x1:0,x2:240,y1:y,y2:y,stroke:'currentColor','stroke-opacity':'.16','stroke-width':1,'vector-effect':'non-scaling-stroke'}));
 const descriptions=[];
 series.slice(0,2).forEach((points,index)=>{
  const id='spectrum-'+(++nextId),color=index?'var(--spectrum-upload)':'var(--spectrum-main)';
  const gradient=svg('linearGradient',{id,x1:0,y1:0,x2:0,y2:1});
  gradient.append(svg('stop',{offset:'0%','stop-color':color,'stop-opacity':'.32'}),svg('stop',{offset:'100%','stop-color':color,'stop-opacity':'.015'}));defs.append(gradient);
  const data=points.slice(-240).filter(p=>Number.isFinite(p?.at)&&Number.isFinite(p?.value)&&p.value>=0&&p.at>=start&&p.at<=end);
  if(!data.length)return;
  const values=data.map(p=>p.value);
  descriptions.push((index?secondaryLabel||'Upload':series.length>1?'Download':label)+': min '+Math.min(...values).toFixed(1)+', latest '+values.at(-1).toFixed(1)+', max '+Math.max(...values).toFixed(1)+' '+unit);
  const gaps=data.slice(1).map((p,i)=>p.at-data[i].at).filter(n=>n>0).sort((a,b)=>a-b);
  const typical=gaps.length?gaps[Math.floor(gaps.length/2)]:0;
  let segment=[];
  const flush=()=>{
   if(!segment.length)return;
   const path=segment.map(([x,y],i)=>(i?'L':'M')+x.toFixed(2)+' '+y.toFixed(2)).join(' ');
   if(segment.length>1){
    graphic.append(svg('path',{d:path+' L'+segment.at(-1)[0]+' 64 L'+segment[0][0]+' 64 Z',fill:'url(#'+id+')'}));
    graphic.append(svg('path',{d:path,fill:'none',stroke:color,'stroke-width':'1.5','vector-effect':'non-scaling-stroke','stroke-linecap':'round','stroke-linejoin':'round'}));
   }else graphic.append(svg('circle',{cx:segment[0][0],cy:segment[0][1],r:1.5,fill:color}));
   segment=[];
  };
  data.forEach((p,i)=>{if(i&&typical&&p.at-data[i-1].at>(axes?Math.min(typical*1.8,(end-start)*.25):typical*3))flush();segment.push([2+(p.at-start)/(end-start)*236,60-Math.min(1,p.value/max)*56])});flush();
 });
 graphic.setAttribute('aria-label',label+'. '+descriptions.join('. '));
 if(axes)addAxes(box,graphic,series,start,end,max,aggregate,live,liveAt);else box.append(graphic);
 box.title=descriptions.join(' · ');return box;
}

// Interactive axes use observation timestamps and values, never interpolated samples.
export function speedLabel(n){
 if(!Number.isFinite(n)||n<0)return 'Unavailable';
 const units=['B/s','KiB/s','MiB/s','GiB/s'];let i=0;
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n)+' '+units[i];
}
function clock(at,span){
 return new Date(at*1000).toLocaleTimeString(undefined,{hour:'2-digit',minute:'2-digit',...(span<=900?{second:'2-digit'}:{})});
}
function addAxes(box,graphic,series,start,end,max,aggregate,live,liveAt){
 box.classList.add('has-axes');
 const layout=el('div','','spectrum-axis-layout'),scale=el('div','','spectrum-axis-scale'),plot=el('div','','spectrum-axis-plot');
 for(const n of [max,max*2/3,max/3,0])scale.append(el('span',speedLabel(n)));
 const pointsMarker=[0,1].map(i=>svg('circle',{r:2.5,fill:i?'var(--spectrum-upload)':'var(--spectrum-main)',stroke:'var(--surface)','stroke-width':1,visibility:'hidden','vector-effect':'non-scaling-stroke'}));
 const marker=svg('line',{x1:0,x2:0,y1:0,y2:64,stroke:'currentColor','stroke-width':1,'stroke-dasharray':'3 3',visibility:'hidden','vector-effect':'non-scaling-stroke'});
 graphic.append(marker,...pointsMarker);
 graphic.setAttribute('tabindex','0');graphic.setAttribute('role','group');
 graphic.setAttribute('aria-label','Host network samples. Use left and right arrow keys to inspect observations.');
 const times=[...new Set(series.flat().filter(p=>Number.isFinite(p?.at)&&Number.isFinite(p?.value)&&p.value>=0&&p.at>=start&&p.at<=end).map(p=>p.at))].sort((a,b)=>a-b);
 const detail=el('div','','spectrum-sample-detail');detail.setAttribute('role','status');detail.hidden=true;
 const labels=el('div','','spectrum-axis-times');for(const t of [start,(start+end)/2,end])labels.append(el('span',clock(t,end-start)));
 const intervals=times.slice(1).map((v,i)=>v-times[i]).filter(v=>v>0).sort((a,b)=>a-b);
 const tolerance=intervals.length?Math.min(intervals[Math.floor(intervals.length/2)]*.6,(end-start)*.125):0;
 let index=0;
 const show=i=>{
  if(!times.length)return;
  index=Math.max(0,Math.min(times.length-1,i));const at=times[index];
  const x=2+(at-start)/(end-start)*236;marker.setAttribute('x1',x);marker.setAttribute('x2',x);marker.setAttribute('visibility','visible');
  const readings=series.slice(0,2).map((points,k)=>{
   const sample=points.find(p=>p.at===at&&Number.isFinite(p.value)&&p.value>=0);
   const dot=pointsMarker[k];if(sample){dot.setAttribute('cx',x);dot.setAttribute('cy',60-Math.min(1,sample.value/max)*56);dot.setAttribute('visibility','visible')}else dot.setAttribute('visibility','hidden');
   return (k?'TX':'RX')+': '+(sample?speedLabel(sample.value):'No sample');
  });
  detail.textContent=new Date(at*1000).toLocaleString()+' · '+readings.join(' · ');detail.hidden=false;
  detail.style.setProperty('--sample-position',Math.max(0,Math.min(100,(at-start)/(end-start)*100))+'%');
 };
 const atPointer=e=>{
  const rect=graphic.getBoundingClientRect();if(!rect.width)return;
  const t=start+Math.max(0,Math.min(1,(e.clientX-rect.left)/rect.width))*(end-start);
  let nearest=0;for(let i=1;i<times.length;i++)if(Math.abs(times[i]-t)<Math.abs(times[nearest]-t))nearest=i;
  if(Math.abs(times[nearest]-t)>tolerance){
   marker.setAttribute('visibility','hidden');pointsMarker.forEach(d=>d.setAttribute('visibility','hidden'));detail.textContent='No recorded sample at this time';detail.hidden=false;return;
  }
  show(nearest);
 };
 graphic.addEventListener('pointermove',e=>{if(e.pointerType==='mouse')atPointer(e)});
 graphic.addEventListener('pointerdown',atPointer);
 graphic.addEventListener('pointerleave',e=>{if(e.pointerType==='mouse'&&document.activeElement!==graphic){detail.hidden=true;marker.setAttribute('visibility','hidden');pointsMarker.forEach(d=>d.setAttribute('visibility','hidden'))}});
 graphic.addEventListener('focus',()=>show(times.length-1));
 graphic.addEventListener('blur',()=>{detail.hidden=true;marker.setAttribute('visibility','hidden');pointsMarker.forEach(d=>d.setAttribute('visibility','hidden'))});
 graphic.addEventListener('keydown',e=>{
  const next={ArrowLeft:index-1,ArrowRight:index+1,Home:0,End:times.length-1}[e.key];
  if(next!==undefined){e.preventDefault();show(next)}
  if(e.key==='Escape'){detail.hidden=true;marker.setAttribute('visibility','hidden');pointsMarker.forEach(d=>d.setAttribute('visibility','hidden'))}
 });
 const stats=el('div','','spectrum-rate-stats');
 for(const [i,points] of series.slice(0,2).entries()){
  const values=sampleRateStats(points,start,end);const item=el('div','','spectrum-rate-stat');
  item.dataset.series=i?'upload':'download';
  const heading=el('strong',i?'TX':'RX');heading.prepend(iconNode(i?'upload':'download'));
  const history=el('div','','spectrum-rate-history');
  history.append(el('span',values?(aggregate?'Hourly mean ':'Avg ')+speedLabel(values.average):'Avg unavailable'),
   el('span',values?(aggregate?'Hourly peak ':'Peak ')+speedLabel(values.peak):'Peak unavailable'));
  item.append(heading,history);
  stats.append(item);
 }
 plot.append(graphic,detail,labels);layout.append(scale,plot);box.append(layout,stats);
}

export function sampleRateStats(points,start,end){
 const data=Array.isArray(points)?points.slice(-240).filter(p=>Number.isFinite(p?.at)&&p.at>=start&&p.at<=end&&Number.isFinite(p.value)&&p.value>=0).sort((a,b)=>a.at-b.at):[];
 if(!data.length)return null;
 // Current is only the latest observation in the requested range.
 return {current:end-data.at(-1).at<=25?data.at(-1).value:null,latest:data.at(-1).value,average:data.reduce((sum,p)=>sum+p.value,0)/data.length,peak:Math.max(...data.map(p=>p.value))};
}

export function liveRateValue(live,at,now,key){
 const value=live?.[key];
 return Number.isFinite(at)&&at<=now+5&&now-at<=25&&Number.isFinite(value)&&value>=0?value:null;
}

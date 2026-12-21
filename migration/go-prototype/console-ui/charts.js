// Charts consume observed samples only. Missing values break the line.
const ns='http://www.w3.org/2000/svg';
const svgNode=(tag,attrs={})=>{const n=document.createElementNS(ns,tag);for(const [k,v] of Object.entries(attrs))n.setAttribute(k,String(v));return n};
// A small, non-interactive graphic inside an accessible detail button.
export function inlineSparkline(values,{secondary=[],label='History',unit='',stale=false,animate=false,onExpand}={}){
 const valid=v=>typeof v==='number'&&Number.isFinite(v)&&v>=0;
 const series=[values.slice(-240),secondary.slice(-240)].filter(a=>a.some(valid));
 const box=document.createElement('div');box.className='inline-trend';
 if(!series.some(a=>a.filter(valid).length>=2))return box;
 const button=document.createElement('button');button.type='button';button.className='spark-button';
 const summaries=series.map(a=>seriesStats(a)).filter(Boolean);
 const summary=summaries.map(s=>`min ${s.min.toFixed(1)}, latest ${s.latest.toFixed(1)}, max ${s.max.toFixed(1)} ${unit}`).join('; ');
 button.setAttribute('aria-label',`${label}${stale?' (stale)':''}: ${summary}. Expand history`);button.title=`${label}: ${summary}`;
 const svg=svgNode('svg',{viewBox:'0 0 160 28',preserveAspectRatio:'none','aria-hidden':'true'});
 const max=Math.max(1,...series.flat().filter(valid));
 series.forEach((a,index)=>{
  let segment=[];const flush=()=>{if(!segment.length)return;const path=segment.map(([x,y],i)=>`${i?'L':'M'}${x},${y}`).join(' ');
   if(segment.length>1){svg.append(svgNode('path',{d:`${path} L${segment.at(-1)[0]},28 L${segment[0][0]},28 Z`,class:index?'spark-area secondary':'spark-area'}));svg.append(svgNode('path',{d:path,class:index?'spark-line secondary':'spark-line','vector-effect':'non-scaling-stroke'}))}
   else svg.append(svgNode('circle',{cx:segment[0][0],cy:segment[0][1],r:1.5,class:index?'spark-dot secondary':'spark-dot'}));segment=[]};
  a.forEach((v,i)=>{if(!valid(v)){flush();return}segment.push([2+i*156/Math.max(1,a.length-1),26-v/max*23])});flush();
 });
 if(animate)box.classList.add('spark-animate');button.append(svg);button.onclick=()=>onExpand?.(button);box.append(button);
 if(stale){const note=document.createElement('span');note.className='spark-status';note.textContent='Stale history';box.append(note)}
 return box;
}
export function seriesStats(values){const v=values.filter(x=>typeof x==='number'&&Number.isFinite(x)&&x>=0);return v.length?{min:Math.min(...v),latest:v.at(-1),max:Math.max(...v)}:null}
export function chart(values,{kind='line',secondary=[],label='History',unit='',animate=false}={}){
 values=values.slice(-240);secondary=secondary.slice(-240);
 const box=document.createElement('div');box.className='chart';
 const stats=seriesStats(values)||seriesStats(secondary);if(!stats){box.textContent='No data';return box}
 box.tabIndex=0;box.setAttribute('aria-label',label+' chart details');box.onclick=()=>box.classList.toggle('show-tip');
 box.onkeydown=e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();box.classList.toggle('show-tip')}if(e.key==='Escape')box.classList.remove('show-tip')};
 const graphic=svgNode('svg',{viewBox:'0 0 240 64',role:'img','aria-label':`${label}: minimum ${stats.min}, latest ${stats.latest}, maximum ${stats.max} ${unit}`,preserveAspectRatio:'none'});
 if(animate)box.classList.add('chart-animate');
 const all=[...values,...secondary].filter(v=>typeof v==='number'&&Number.isFinite(v)&&v>=0), max=Math.max(1,...all);
 const draw=(list,cls)=>{let path='',connected=false;const points=[];
  list.forEach((v,i)=>{if(typeof v!=='number'||!Number.isFinite(v)||v<0){connected=false;return}const x=4+i*232/Math.max(1,list.length-1),y=60-v/max*56;path+=`${connected?'L':'M'}${x},${y} `;connected=true;points.push([x,y])});
  if(kind==='bar'){for(const [x,y] of points)graphic.append(svgNode('rect',{x:x-2,y,width:4,height:60-y, class:cls}));return}
  if(kind==='area'&&points.length===list.length&&points.length>1)graphic.append(svgNode('path',{d:`${path} L${points.at(-1)[0]},60 L${points[0][0]},60 Z`,class:'chart-area'}));
  graphic.append(svgNode('path',{d:path,fill:'none',class:cls,'stroke-width':2,'vector-effect':'non-scaling-stroke'}));
  if(points.length===1)graphic.append(svgNode('circle',{cx:points[0][0],cy:points[0][1],r:2,class:cls}));
 };
 draw(values,'chart-line');if(secondary.length)draw(secondary,'chart-secondary');box.append(graphic);
 const describe=s=>`Min ${s.min.toFixed(1)} · Latest ${s.latest.toFixed(1)} · Max ${s.max.toFixed(1)} ${unit}`;
 const tip=document.createElement('span');tip.className='chart-tip';tip.textContent=describe(stats)+(seriesStats(secondary)?' · Second series: '+describe(seriesStats(secondary)):'');box.append(tip);
 return box;
}
export function capacityBar(used,reserved,limit){
 const box=document.createElement('div');box.className='capacity-track';
 if(![used,reserved,limit].every(n=>Number.isFinite(n)&&n>=0)||limit<=0){box.textContent='Unavailable';return box}
 box.setAttribute('role','img');box.setAttribute('aria-label',`${used} used, ${reserved} reserved, ${limit} maximum`);
 for(const [n,cls] of [[used,'used'],[reserved,'reserved']]){const part=document.createElement('span');part.className=cls;part.style.width=`${Math.min(100,n/limit*100)}%`;box.append(part)}return box;
}
export function progressBar(value,max=100){return capacityBar(value,0,max)}

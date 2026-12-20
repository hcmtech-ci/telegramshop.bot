// Time ranges use actual observation timestamps. Hourly values are bucket means.
export const monitorRanges=[['2m',120],['15m',900],['1h',3600],['24h',86400]];
export const monitorFields=['cpu','ram','disk','rx','tx'];
export function hostCounterLabel(c){
 if(!c||!['interface','all-non-loopback'].includes(c.scope))return 'Host cumulative counters unavailable';
 const validCounter=s=>typeof s==='string'&&/^(0|[1-9][0-9]{0,19})$/.test(s)&&BigInt(s)<=18446744073709551615n;
 if(!validCounter(c.rx_bytes)||!validCounter(c.tx_bytes))return 'Host cumulative counters unavailable';
 const format=s=>new Intl.NumberFormat().format(BigInt(s))+' B';
 return 'Host totals · RX '+format(c.rx_bytes)+' · TX '+format(c.tx_bytes)+' · '+(c.scope==='interface'?'selected interface':'all non-loopback interfaces')+' · since interface reset';
}
const valid=n=>typeof n==='number'&&Number.isFinite(n)&&n>=0;
const pct=b=>b&&valid(b.used)&&valid(b.total)&&b.total>0&&b.used<=b.total?100*b.used/b.total:null;
export function hostValues(h){
 return {cpu:valid(h?.cpu_percent)&&h.cpu_percent<=100?h.cpu_percent:null,
  ram:pct(h?.memory),disk:pct(h?.disk),rx:valid(h?.network?.rx_bytes_per_sec)?h.network.rx_bytes_per_sec:null,
  tx:valid(h?.network?.tx_bytes_per_sec)?h.network.tx_bytes_per_sec:null};
}
export function freshHost(h,now=Date.now()/1000){
 return !!h&&valid(h.sampled_at)&&h.sampled_at>=now-25&&h.sampled_at<=now+5;
}
export function monitorSeries(rows,range,now=Date.now()/1000){
 const duration=monitorRanges.find(([id])=>id===range)?.[1];
 const out=Object.fromEntries(monitorFields.map(k=>[k,[]]));
 if(!duration||!Array.isArray(rows))return out;
 const seen=new Set();
 for(const row of rows.slice(0,240)){
  const h=row?.data?.Host, hourly=range==='24h';
  const at=hourly?row?.cursor:h?.sampled_at;
  if(!valid(at)||at>now+5||at<now-duration||seen.has(at))continue;
  seen.add(at);
  const values=hourly?row?.data?.Mean:hostValues(h);
  for(const k of monitorFields){
   const value=hourly&&!(row?.data?.Count?.[k]>0)?null:values?.[k];
   if(valid(value)&&(k==='rx'||k==='tx'||value<=100))out[k].push({at,value});
  }
 }
 for(const k of monitorFields)out[k].sort((a,b)=>a.at-b.at);
 return out;
}
// Require at least two distinct observations spanning most of the requested window.
export function hasCoverage(points,range,now=Date.now()/1000){
 const duration=monitorRanges.find(([id])=>id===range)?.[1];
 const maxAge={'2m':45,'15m':180,'1h':300,'24h':7200}[range];
 return !!duration&&Array.isArray(points)&&points.length>=2&&points.at(-1).at<=now+5&&now-points.at(-1).at<=maxAge&&points.at(-1).at-points[0].at>=duration*.75;
}

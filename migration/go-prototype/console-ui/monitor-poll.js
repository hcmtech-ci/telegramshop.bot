import {request} from './api.js';
import {freshHost,monitorRanges,monitorSeries,hasCoverage,monitorFields} from './monitor-series.js';
// One timer per active panel per page. No background requests while hidden.
const active=new Map();
export function subscribePanelMonitor(id,listener){
 const key=String(id);
 if(!/^[1-9]\d*$/.test(key))throw Error('Invalid panel');
 let entry=active.get(key);
 if(!entry){
  entry={listeners:new Set(),timer:null,expiry:null,denied:false,controller:null,busy:false,historyAt:0,raw:null,hours:null,reading:null,lastAt:null,state:'loading',disposed:false};
  active.set(key,entry);
  const publish=()=>{
   const now=Date.now()/1000,ranges={};
   for(const [range] of monitorRanges){
    const series=monitorSeries(range==='24h'?entry.hours:entry.raw,range,now);
    const available=monitorFields.some(k=>hasCoverage(series[k],range));
    ranges[range]={series,available};
   }
   clearTimeout(entry.expiry);
   if(freshHost(entry.reading,now)&&!document.hidden)entry.expiry=setTimeout(publish,Math.max(1,(entry.reading.sampled_at+25-now)*1000+5));
   const state={denied:entry.denied,reading:freshHost(entry.reading,now)?entry.reading:null,
    freshness:freshHost(entry.reading,now)?'fresh':entry.reading||entry.lastAt!=null&&now-entry.lastAt>25?'stale':entry.state==='loading'?'loading':'unavailable',ranges};
   for(const cb of entry.listeners)cb(state);
  };
  const schedule=()=>{clearTimeout(entry.timer);if(!entry.disposed&&!entry.denied&&!document.hidden)entry.timer=setTimeout(tick,10000)};
  const tick=async()=>{
   if(entry.disposed||document.hidden||entry.busy)return;
   entry.busy=true;entry.controller=new AbortController();const signal=entry.controller.signal;
   try{
    const live=request('/api/panels/'+key+'/monitoring',{signal}).then(r=>{
     if(String(r?.panel_id)!==key)throw Error('Scope mismatch');
     entry.reading=r?.available?r.reading:null;entry.state=entry.reading?'fresh':'unavailable';if(freshHost(entry.reading))entry.lastAt=entry.reading.sampled_at;
    }).catch(e=>{if(!signal.aborted){entry.reading=null;entry.state='unavailable';if(e.status===401||e.status===403){entry.denied=true;entry.lastAt=null;entry.raw=entry.hours=null}}});
    const history=Date.now()-entry.historyAt>=60000?Promise.all(['samples','hours'].map(kind=>
     request('/api/health/'+key+'/'+kind,{signal}).then(rows=>{if(!signal.aborted)entry[kind==='samples'?'raw':'hours']=Array.isArray(rows)?rows:[]}).catch(e=>{if(!signal.aborted&&(e.status===401||e.status===403)){entry.denied=true;entry.lastAt=null;entry.reading=entry.raw=entry.hours=null}})))
     .then(()=>{if(!signal.aborted)entry.historyAt=Date.now()}):Promise.resolve();
    await Promise.all([live,history]);
   }finally{entry.busy=false;if(!entry.disposed){publish();schedule()}}
  };
  entry.visibility=()=>{clearTimeout(entry.timer);if(document.hidden){clearTimeout(entry.expiry);entry.controller?.abort()}else if(!entry.busy){publish();tick()}};
  entry.refresh=()=>{if(!entry.busy){entry.historyAt=0;clearTimeout(entry.timer);tick()}};
  entry.publish=publish;entry.tick=tick;
  document.addEventListener('visibilitychange',entry.visibility);
 }
 entry.listeners.add(listener);entry.publish();if(!entry.busy&&!entry.timer)entry.tick();
 return {refresh:entry.refresh,dispose(){
  entry.listeners.delete(listener);if(entry.listeners.size)return;
  entry.disposed=true;clearTimeout(entry.timer);clearTimeout(entry.expiry);entry.controller?.abort();
  document.removeEventListener('visibilitychange',entry.visibility);active.delete(key);
 }};
}

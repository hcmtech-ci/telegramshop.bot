// A panel view must never merge observations from another panel.
const count=n=>Number.isSafeInteger(n)&&n>=0;
const same=(row,key,id)=>row&&String(row[key])===String(id);
// Match the allocator's 15-second evidence window.
export function freshPanelCapacity(cap,now=Date.now()){
 const at=Date.parse(cap?.last_successful_sync||'');
 return cap?.fresh===true&&Number.isFinite(at)&&at<=now+1000&&now-at<=15000;
}
export function panelOverviewData(id,{overview,capacity,health}){
 const matches=Array.isArray(overview?.panels)?overview.panels.filter(p=>same(p,'id',id)):[];
 const panel=matches.length===1?matches[0]:null;
 const connected=panel?.status==='connected';
 const inbounds=connected&&Array.isArray(panel.inbounds)&&panel.inbounds.every(i=>count(i.id)&&i.id>0)?panel.inbounds:null;
 const enabled=inbounds&&inbounds.every(i=>typeof i.enable==='boolean')?inbounds.filter(i=>i.enable).length:null;
 const cap=same(capacity,'panel_id',id)?capacity:null;
 const report=same(health,'Panel',id)?health:null;
 const sum=key=>inbounds&&inbounds.every(i=>count(i[key]))&&count(inbounds.reduce((n,i)=>n+i[key],0))?inbounds.reduce((n,i)=>n+i[key],0):null;
 return {panel,connected,inbounds,capacity:cap,health:report,
  clients:connected&&count(panel.client_counts?.total)?panel.client_counts.total:null,
  online:connected&&count(panel.online_clients)?panel.online_clients:null,
  inboundCount:inbounds?.length??null,enabledInbounds:enabled,disabledInbounds:enabled==null?null:inbounds.length-enabled,upload:sum('up'),download:sum('down')};
}

// Panel inbound up/down are reported from the panel's perspective.
// The monitoring contract currently exposes host rates, not cumulative bytes.
export function trafficSummary(id,overview){
 const data=panelOverviewData(id,{overview});
 const total=Number.isSafeInteger(data.upload)&&Number.isSafeInteger(data.download)&&Number.isSafeInteger(data.upload+data.download)?data.upload+data.download:null;
 return [{source:'VPN',received:data.upload,sent:data.download,total},
  {source:'Host',received:null,sent:null,total:null}];
}

export function formatTrafficBytes(n,locale){
 if(!Number.isSafeInteger(n)||n<0)return 'Unavailable';
 const units=['B','KiB','MiB','GiB','TiB','PiB'];let i=0;
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return new Intl.NumberFormat(locale,{maximumFractionDigits:i===0?0:2}).format(n)+' '+units[i];
}

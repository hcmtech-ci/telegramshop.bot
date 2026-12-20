const valid=n=>Number.isSafeInteger(n)&&n>=0;
export function dataSize(n){
 if(!valid(n))return 'Unavailable';
 const units=['B','KiB','MiB','GiB','TiB','PiB'];let i=0;
 while(n>=1024&&i<units.length-1){n/=1024;i++}
 return new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(n)+' '+units[i];
}
export function clientUsage(c){
 const used=valid(c?.used_bytes)?c.used_bytes:null,quota=valid(c?.quota_bytes)?c.quota_bytes:null;
 if(c?.unlimited_quota===true)return {text:(used==null?'Usage unavailable':dataSize(used)+' used')+' · Unlimited data',percent:null};
 if(used==null||quota==null||quota===0)return {text:'Usage or quota unavailable',percent:null};
 const remaining=valid(c?.remaining_bytes)?c.remaining_bytes:Math.max(0,quota-used);
 const percent=used/quota*100;
 const pct=percent>0&&percent<.1?'<0.1%':new Intl.NumberFormat(undefined,{maximumFractionDigits:1}).format(percent)+'%';
 return {text:dataSize(used)+' / '+dataSize(quota)+' · '+pct+' · '+dataSize(remaining)+' left',percent:Math.min(100,percent)};
}
export function clientExpiry(c){
 if(c?.unlimited_validity===true)return 'Unlimited validity';
 return Number.isSafeInteger(c?.expiry_ms)&&c.expiry_ms>0&&c.expiry_ms<=8640000000000000?'Expires '+new Date(c.expiry_ms).toLocaleDateString():'Expiry unavailable';
}

export function quotaState(c){
 return c?.unlimited_quota!==true&&valid(c?.quota_bytes)&&c.quota_bytes>0&&valid(c?.remaining_bytes)&&c.remaining_bytes===0?'Quota exhausted':null;
}

export function clientCardMetrics(c){
 const used=valid(c?.used_bytes)?c.used_bytes:null,quota=valid(c?.quota_bytes)?c.quota_bytes:null;
 const unlimited=c?.unlimited_quota===true;
 const remaining=!unlimited&&quota>0&&used!=null?(valid(c?.remaining_bytes)?c.remaining_bytes:Math.max(0,quota-used)):null;
 const percent=!unlimited&&quota>0&&used!=null?Math.min(100,used/quota*100):null;
 return {used,quota,remaining,percent,unlimited,level:percent==null?'unknown':percent>=100||remaining===0?'full':percent>=80?'near':'normal'};
}
export function catalogSummary(catalog,panel,inbound){
 const v=catalog?.summary,validCount=n=>Number.isSafeInteger(n)&&n>=0;
 if(String(catalog?.panel_id)!==String(panel)||String(catalog?.inbound_id)!==String(inbound)||!v||
  ![v.total,v.online,v.offline,v.unknown].every(validCount)||v.online+v.offline+v.unknown!==v.total)return null;
 return v;
}

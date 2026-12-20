import test from 'node:test';
import assert from 'node:assert/strict';
import {freshHost,hostValues,monitorSeries,hasCoverage} from './console-ui/monitor-series.js';
import {subscribePanelMonitor} from './console-ui/monitor-poll.js';
const now=200000;
const sample=(at,cpu=30)=>({cursor:at,data:{Host:{sampled_at:at,cpu_percent:cpu,memory:{used:2,total:4},disk:{used:1,total:4},network:{rx_bytes_per_sec:120,tx_bytes_per_sec:40}}}});
test('25 second boundary and missing metrics',()=>{
 assert.equal(freshHost({sampled_at:now-25},now),true);
 assert.equal(freshHost({sampled_at:now-26},now),false);
 assert.equal(freshHost({sampled_at:now+6},now),false);
 assert.deepEqual(hostValues(null),{cpu:null,ram:null,disk:null,rx:null,tx:null});
 assert.equal(hostValues({memory:{used:5,total:4}}).ram,null);
});
test('observed timestamps, gaps, duplicates and hourly means',()=>{
 const data=monitorSeries([sample(now-5),sample(now-65),sample(now-65),sample(now-180),sample(now+10)],'2m',now);
 assert.deepEqual(data.cpu.map(p=>p.at),[now-65,now-5]);
 assert.equal(data.rx[0].value,120);assert.equal(data.tx[0].value,40);
 assert.equal(hasCoverage(data.cpu,'2m',now),false);
 assert.equal(hasCoverage([{at:now-110,value:3},{at:now-1,value:4}],'2m',now),true);
 const hourly=monitorSeries([{cursor:now-3600,data:{Mean:{cpu:25,rx:10},Count:{cpu:2,rx:1}}}],'24h',now);
 assert.equal(hourly.cpu[0].value,25);assert.deepEqual(hourly.tx,[]);
});
test('shared poller isolates panels and stops on permission denial',async()=>{
 const oldFetch=globalThis.fetch,oldDoc=globalThis.document,paths=[];
 globalThis.document={hidden:false,addEventListener(){},removeEventListener(){}};
 globalThis.fetch=async path=>{
  paths.push(path);
  const body=path.endsWith('/monitoring')?{panel_id:Number(path.split('/')[3]),available:true,reading:{sampled_at:Math.floor(Date.now()/1000),cpu_percent:12}}:[];
  if(path.includes('/2/'))return {ok:false,status:403};
  return {ok:true,status:200,text:async()=>JSON.stringify(body)};
 };
 const a=[],b=[],denied=[];
 const one=subscribePanelMonitor(1,s=>a.push(s)),two=subscribePanelMonitor(1,s=>b.push(s)),other=subscribePanelMonitor(2,s=>denied.push(s));
 try{
  await new Promise(r=>setTimeout(r,40));
  assert.equal(paths.filter(p=>p==='/api/panels/1/monitoring').length,1);
  assert.equal(a.at(-1).reading.cpu_percent,12);assert.equal(b.at(-1).reading.cpu_percent,12);
  assert.equal(denied.at(-1).denied,true);assert.equal(denied.at(-1).reading,null);
 }finally{one.dispose();two.dispose();other.dispose();globalThis.fetch=oldFetch;globalThis.document=oldDoc}
});

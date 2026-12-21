import test from 'node:test';
import assert from 'node:assert/strict';
import {clientUsage,clientExpiry,quotaState} from './console-ui/panel-client-display.js';
import {inboundCapacityState} from './console-ui/panel-inbound-capacity.js';
import {panelHealth} from './console-ui/panel-selected-header.js';
import {sampleRateStats} from './console-ui/spectrum-chart.js';
test('usage distinguishes tiny, unlimited, unknown and exhausted',()=>{
 assert.match(clientUsage({used_bytes:1,quota_bytes:100000,remaining_bytes:99999}).text,/<0\.1%/);
 assert.match(clientUsage({used_bytes:42,unlimited_quota:true}).text,/Unlimited/);
 assert.equal(clientUsage({used_bytes:1,quota_bytes:null}).percent,null);
 assert.equal(quotaState({quota_bytes:10,remaining_bytes:0}),'Quota exhausted');
 assert.equal(clientExpiry({unlimited_validity:true}),'Unlimited validity');
 assert.equal(clientExpiry({expiry_ms:null}),'Expiry unavailable');
});
test('capacity includes reservations and excludes disabled slots',()=>{
 const now=Date.now(),row={inbound_id:13,actual_clients:6,reserved_clients:1,available_clients:1,max_clients:8,eligible:true};
 const cap={panel_id:1,fresh:true,last_successful_sync:new Date(now).toISOString(),inbounds:[row]};
 assert.equal(inboundCapacityState(cap,13,1,now).state,'Nearly full');
 assert.equal(inboundCapacityState({...cap,inbounds:[{...row,eligible:false}]},13,1,now).allocatable,false);
 assert.equal(inboundCapacityState(cap,13,2,now).state,'Unavailable');
 assert.equal(inboundCapacityState(cap,13,1,now+15001).state,'Unavailable');
 assert.equal(inboundCapacityState({...cap,inbounds:[{...row,actual_clients:7,full:true}]},13,1,now).state,'Full');
});
test('health freshness requires scoped valid evidence',()=>{
 const r={Panel:1,Fresh:true,Policy:{Interval:60},Latest:{At:1000,State:'healthy'}};
 assert.equal(panelHealth(r,1,1100).fresh,true);
 assert.equal(panelHealth(r,1,1121).fresh,false);
 assert.equal(panelHealth(r,2,1100).state,'Unavailable');
});
test('rate statistics exclude missing and out of range samples',()=>{
 assert.equal(sampleRateStats([],0,100),null);
 assert.deepEqual(sampleRateStats([{at:1,value:2},{at:50,value:8},{at:99,value:4},{at:101,value:99}],0,100),
  {current:4,latest:4,average:14/3,peak:8});
 assert.equal(sampleRateStats([{at:1,value:2}],0,100).current,null);
});

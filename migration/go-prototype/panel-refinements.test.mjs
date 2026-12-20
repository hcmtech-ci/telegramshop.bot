import test from 'node:test';
import assert from 'node:assert/strict';
import {speedLabel} from './console-ui/spectrum-chart.js';
import {inboundCapacityValues} from './console-ui/panel-inbound-capacity.js';
test('network speed labels preserve missing versus zero',()=>{
 assert.equal(speedLabel(null),'Unavailable');
 assert.equal(speedLabel(-1),'Unavailable');
 assert.equal(speedLabel(0),'0 B/s');
 assert.equal(speedLabel(1024),'1 KiB/s');
});
test('inbound capacity rejects stale, foreign and incomplete evidence',()=>{
 const now=Date.now(),cap={panel_id:1,fresh:true,last_successful_sync:new Date(now).toISOString(),
  inbounds:[{inbound_id:13,actual_clients:7,reserved_clients:1,available_clients:0,max_clients:8}]};
 assert.deepEqual(inboundCapacityValues(cap,13,1,now),[7,1,0,8]);
 assert.equal(inboundCapacityValues(cap,13,2,now),null);
 assert.equal(inboundCapacityValues(cap,13,1,now+15001),null);
 assert.equal(inboundCapacityValues(cap,14,1,now),null);
 assert.equal(inboundCapacityValues({...cap,inbounds:[{inbound_id:13,actual_clients:7}]},13,1,now),null);
});

import {liveRateValue,sampleRateStats} from './console-ui/spectrum-chart.js';
test('live network values are independent of historical sample statistics',()=>{
 const history=[{at:90,value:10},{at:95,value:20}];
 assert.equal(sampleRateStats(history,0,100).latest,20);
 assert.equal(liveRateValue({tx:42},99,100,'tx'),42);
 assert.equal(liveRateValue({tx:0},99,100,'tx'),0);
 assert.equal(liveRateValue({tx:42},74,100,'tx'),null);
 assert.equal(liveRateValue({tx:42},106,100,'tx'),null);
 assert.equal(liveRateValue({},99,100,'tx'),null);
});

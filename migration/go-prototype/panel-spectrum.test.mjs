import test from 'node:test';
import assert from 'node:assert/strict';
import {clientCardMetrics,catalogSummary} from './console-ui/panel-client-display.js';
import {liveRateValue,sampleRateStats} from './console-ui/spectrum-chart.js';

test('client usage colors distinguish normal, near, full and unknown',()=>{
 assert.equal(clientCardMetrics({used_bytes:24,quota_bytes:100}).level,'normal');
 assert.equal(clientCardMetrics({used_bytes:80,quota_bytes:100}).level,'near');
 assert.equal(clientCardMetrics({used_bytes:100,quota_bytes:100}).level,'full');
 assert.equal(clientCardMetrics({used_bytes:120,quota_bytes:100}).percent,100);
 assert.equal(clientCardMetrics({unlimited_quota:true,used_bytes:20,quota_bytes:0}).percent,null);
 assert.equal(clientCardMetrics({used_bytes:null,quota_bytes:100}).level,'unknown');
});
test('summary requires complete matching inbound scope and reconciled totals',()=>{
 const catalog={panel_id:1,inbound_id:13,summary:{total:55,online:7,offline:47,unknown:1}};
 assert.deepEqual(catalogSummary(catalog,1,13),catalog.summary);
 assert.equal(catalogSummary(catalog,2,13),null);
 assert.equal(catalogSummary(catalog,1,14),null);
 assert.equal(catalogSummary({...catalog,summary:{...catalog.summary,unknown:0}},1,13),null);
 assert.equal(catalogSummary({...catalog,summary:null},1,13),null);
});
test('traffic live data never substitutes historical values or stale readings',()=>{
 assert.equal(liveRateValue({tx:42},99,100,'tx'),42);
 assert.equal(liveRateValue({tx:42},74,100,'tx'),null);
 assert.equal(liveRateValue(null,99,100,'tx'),null);
 assert.equal(sampleRateStats([{at:90,value:10},{at:95,value:20}],0,100).average,15);
});

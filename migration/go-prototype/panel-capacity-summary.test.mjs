import test from 'node:test';
import assert from 'node:assert/strict';
import {capacitySummaryValues} from './console-ui/panel-capacity-summary.js';

const fresh={fresh:true,actual_clients:7,reserved_clients:1,available_clients:77,effective_panel_maximum:85,max_panel_clients:85};
test('uses allocator counts and includes reservations in occupancy',()=>{
 const v=capacitySummaryValues(fresh);
 assert.equal(v.occupied,8);assert.equal(v.available,77);assert.equal(v.limit,85);
 assert.equal(Math.round(v.percent*10)/10,9.4);
});
test('stale and incomplete evidence remains unavailable',()=>{
 assert.equal(capacitySummaryValues({...fresh,fresh:false}),null);
 assert.equal(capacitySummaryValues({...fresh,available_clients:null}),null);
 assert.equal(capacitySummaryValues({...fresh,effective_panel_maximum:undefined}),null);
});
test('effective limits, zero and over-capacity remain distinct',()=>{
 const v=capacitySummaryValues({...fresh,effective_panel_maximum:5,available_clients:0});
 assert.equal(v.configuredLimit,85);assert.equal(v.percent,160);
 assert.equal(capacitySummaryValues({...fresh,effective_panel_maximum:0}).percent,null);
});

test('configured panel limit and eligible inbound override remain distinct',()=>{
 const v=capacitySummaryValues({fresh:true,actual_clients:55,reserved_clients:1,available_clients:8,effective_panel_maximum:64,max_panel_clients:85});
 assert.equal(v.occupied,56);assert.equal(v.limit,64);assert.equal(v.configuredLimit,85);
 assert.equal(v.available,8);assert.equal(v.percent,87.5);
});

test('legacy clients exceeding a default inbound limit are not free capacity',()=>{
 const v=capacitySummaryValues({fresh:true,actual_clients:55,reserved_clients:1,available_clients:0,effective_panel_maximum:8,max_panel_clients:85});
 assert.equal(v.occupied,56);assert.equal(v.limit,8);assert.equal(v.available,0);
 assert.equal(v.percent,700);assert.equal(v.configuredLimit,85);
});
